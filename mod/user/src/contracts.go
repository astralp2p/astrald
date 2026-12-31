package user

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

func (mod *Module) validateActiveContract(signed *auth.SignedContract) error {
	err := mod.Auth.VerifyContract(signed)
	if err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	if !signed.Subject.IsEqual(mod.node.Identity()) {
		return errors.New("local node is not the subject of the contract")
	}
	if signed.Issuer.IsEqual(signed.Subject) {
		return errors.New("local node is the issuer of the contract")
	}
	if signed.ExpiresAt.Time().Before(time.Now()) {
		return auth.ErrContractExpired
	}
	if !user.IsMembership(signed.Contract) {
		return errors.New("contract is not a membership")
	}
	return nil
}

// SetActiveContract stores swarmUser, then signed, as the active contract.
// why the user first: the contract change reads it, and a node-issued membership names a node as issuer.
func (mod *Module) SetActiveContract(swarmUser *astral.Identity, signed *auth.SignedContract) error {
	err := mod.validateActiveContract(signed)
	if err != nil {
		return err
	}

	if err = mod.config.User.Set(mod.ctx, swarmUser); err != nil {
		return err
	}
	return mod.config.ActiveContract.Set(mod.ctx, signed)
}

var errClaimed = errors.New("the node has an active contract")

// claim stores signed and sets it as the active contract of the swarm of
// swarmUser, unless the node has one already, then adds it to SwarmState.
// note: apps registered and memberships indexed before the claim stay out of SwarmState.
func (mod *Module) claim(ctx *astral.Context, swarmUser *astral.Identity, signed *auth.SignedContract) error {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	if mod.ActiveContract() != nil {
		return errClaimed
	}

	_, err := mod.Objects.Store(ctx, mod.Objects.WriteDefault(), signed)
	if err != nil {
		return err
	}

	if err = mod.SetActiveContract(swarmUser, signed); err != nil {
		return err
	}
	mod.addSwarmEntry(signed)
	return nil
}

// ActiveContract returns the active contract, or nil on an unclaimed node.
func (mod *Module) ActiveContract() *auth.SignedContract {
	return mod.config.ActiveContract.Get()
}

// Identity returns the user of this node's swarm, or nil on an unclaimed node.
// note: the issuer of the active contract may be a manager, not the user.
func (mod *Module) Identity() *astral.Identity {
	if mod.ActiveContract() == nil {
		return nil
	}
	return mod.config.User.Get()
}

// onActiveContractChanged reacts to a change of the active contract, and
// clears a stored value that fails validation.
func (mod *Module) onActiveContractChanged(signed *auth.SignedContract) {
	defer mod.reactors.poke()
	if signed.IsNil() {
		mod.log.Info("this node runs without a user")
		// why linkerMu: a linker run that read the old swarm would register tasks for former members.
		mod.linkerMu.Lock()
		mod.pruneSiblings(nil)
		mod.linkerMu.Unlock()
		return
	}

	err := mod.validateActiveContract(signed)
	if err != nil {
		mod.log.Error("invalid active contract in store, clearing: %v", err)
		clearErr := mod.config.ActiveContract.Clear(mod.ctx)
		if clearErr != nil {
			mod.log.Error("error clearing invalid active contract: %v", clearErr)
		}
		return
	}

	mod.log.Info("hello, %v!", mod.Identity())

	mod.recordOwnership()

	// why: authorization reads contracts from the auth index, not the config tree.
	err = mod.Auth.IndexContract(mod.ctx, signed)
	if err != nil {
		mod.log.Error("error indexing active contract: %v", err)
	}
	// why: a crash between the claim's set and add leaves it out of SwarmState.
	mod.addSwarmEntry(signed)

	mod.Nearby.Broadcast()
	mod.runSiblingLinker()
	// why: a peer linked before the claim gets no link-up of its own.
	mod.followLinkedPeers()
}

// ActiveNodeContracts returns the memberships of the swarm of userID in force
// now whose subject and issuer are not expelled, or errBansUnknown before Run
// has built the ban set.
func (mod *Module) ActiveNodeContracts(userID *astral.Identity) ([]*auth.SignedContract, error) {
	if !mod.bansBuilt() {
		return nil, errBansUnknown
	}

	contracts := swarmstate.Memberships(mod.swarmState, userID, time.Now())
	return slices.DeleteFunc(contracts, func(c *auth.SignedContract) bool {
		return mod.isExpelled(userID, c.Subject) || mod.isExpelled(userID, c.Issuer)
	}), nil
}

func (mod *Module) ActiveNodes(userID *astral.Identity) (nodes []*astral.Identity) {
	nodes, _ = mod.activeNodes(userID)
	return
}

func (mod *Module) activeNodes(userID *astral.Identity) (nodes []*astral.Identity, err error) {
	contracts, err := mod.ActiveNodeContracts(userID)
	switch {
	case errors.Is(err, errBansUnknown):
		// note: expected while the node starts; the caller reads it as no member.
		return nil, err
	case err != nil:
		mod.log.Error("error getting active nodes: %v", err)
		return nil, err
	}

	for _, c := range contracts {
		nodes = append(nodes, c.Subject)
	}

	return
}

func (mod *Module) LocalSwarm() (list []*astral.Identity) {
	list, _ = mod.localSwarm()
	return
}

func (mod *Module) localSwarm() ([]*astral.Identity, error) {
	ac := mod.ActiveContract()
	if ac == nil {
		return nil, nil
	}

	return mod.activeNodes(mod.Identity())
}

// WasSwarmMember reports whether SwarmState holds a membership of id in the swarm of the current user, ended or not.
func (mod *Module) WasSwarmMember(id *astral.Identity) bool {
	return swarmstate.IsMember(mod.swarmState, mod.Identity(), id)
}

// IsSwarmMember reports whether id is a current member of the local swarm; a lookup fault reports no member.
func (mod *Module) IsSwarmMember(id *astral.Identity) bool {
	if id.IsZero() {
		return false
	}
	swarm, err := mod.localSwarm()
	if err != nil {
		return false
	}
	return slices.ContainsFunc(swarm, id.IsEqual)
}

func (mod *Module) SwarmPeers() []*astral.Identity {
	return slices.DeleteFunc(mod.LocalSwarm(), mod.node.Identity().IsEqual)
}

// WasOwned reports whether a user contract has ever been active on this node.
func (mod *Module) WasOwned() bool {
	owned := mod.config.Owned.Get()
	return owned != nil && bool(*owned)
}

func (mod *Module) recordOwnership() {
	if mod.WasOwned() {
		return
	}
	owned := astral.Bool(true)
	if err := mod.config.Owned.Set(mod.ctx, &owned); err != nil {
		mod.log.Error("recording ownership history: %v", err)
	}
}
