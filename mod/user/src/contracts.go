package user

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// validateActiveContract enforces the invariant of the active-contract slot:
// both signatures valid, this node is the subject and not the issuer, not
// expired, and it is a membership. Source-independent - the same gate for local setup,
// cold-card, and remote membership.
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

// SetActiveContract writes swarmUser, the user of the swarm signed belongs to,
// then the contract to the durable tree store. It validates up front for a
// synchronous error and to keep an invalid contract out of the store; the store
// is the source of truth and onActiveContractChanged reacts.
//
// why the user first: the contract change reads the user, and a node-issued
// membership names a node as its issuer.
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

// errClaimed answers a claim that another claim has preceded.
var errClaimed = errors.New("the node has an active contract")

// claim stores signed and sets it as the active contract of the swarm of
// swarmUser, unless the node has one already, then backfills SwarmState.
//
// why mu: the check and the set are one transition; two claims would each pass
// an unlocked check, and the second set would replace the first.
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
	mod.backfillSwarmState(signed)
	return nil
}

// backfillSwarmState adds the claim membership to the store, then every
// indexed membership of its user and every indexed hosted_app contract the
// store admits.
//
// why: an unclaimed node's store admits nothing, while the node registers and
// indexes the apps it hosts; the claim anchors them.
// why the claim and the memberships first: a hosted_app contract rests on the
// membership of its host.
// note: only at a claim, never at a load; a node claimed since the store
// exists has fed it from its claim on.
// fixme: a crash between the set of the active contract and this pass leaves
// the earlier contracts out of the store; a load adds only the active contract.
func (mod *Module) backfillSwarmState(claim *auth.SignedContract) {
	mod.addSwarmEntry(claim)

	memberships, err := mod.findMemberships(mod.Identity())
	if err != nil {
		mod.log.Error("find the memberships to add to the swarm state: %v", err)
	}
	hosted, err := mod.Auth.SignedContracts().WithAction(&apphost.HostedAppAction{}).Find(mod.ctx)
	if err != nil {
		mod.log.Error("find the hosted_app contracts to add to the swarm state: %v", err)
	}
	for _, sc := range slices.Concat(memberships, hosted) {
		mod.addSwarmEntry(sc)
	}
}

// ActiveContract returns the active contract from the tree store - the single
// source of truth. Nil when the node is unclaimed.
func (mod *Module) ActiveContract() *auth.SignedContract {
	return mod.config.ActiveContract.Get()
}

// Identity returns the user identity, not the local node identity: the user the
// claim stored, while the node holds an active contract, else nil.
//
// why not the issuer of the active contract: a node that holds the manage_swarm
// power issues the membership of a node it admits, so the issuer need not be
// the user.
func (mod *Module) Identity() *astral.Identity {
	if mod.ActiveContract() == nil {
		return nil
	}
	return mod.config.User.Get()
}

// onActiveContractChanged reacts to a change of the active-contract store,
// driven by Follow at startup and on every write. It keeps no copy - readers
// use ActiveContract(). A stored value that fails validation (stale, corrupt,
// or a stray write) is scrubbed so it never stays live.
func (mod *Module) onActiveContractChanged(signed *auth.SignedContract) {
	defer mod.publishSwarm()
	if signed.IsNil() {
		mod.log.Info("this node runs without a user")
		// why linkerMu: a linker run that read the old swarm before the clear
		// would otherwise register tasks for former members after this prune.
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

	// Authorization resolves contracts through the auth index, not the config
	// tree; an active-but-unindexed contract would break every delegation chain
	// that terminates at the user.
	err = mod.Auth.IndexContract(mod.ctx, signed)
	if err != nil {
		mod.log.Error("error indexing active contract: %v", err)
	}
	// why: a crash after a claim set the active contract and before the claim
	// added it leaves it out of the store, so each load and each change adds it.
	mod.addSwarmEntry(signed)

	mod.Nearby.Broadcast()
	mod.runSiblingLinker()
	// why: a peer linked before a claim gets no link-up of its own, and no
	// member join while this node does not know it as a member.
	mod.followLinkedPeers()
}

// findMemberships returns the active Memberships userID issued, and those a
// node issued that holds an active Membership of userID with the manage_swarm
// power.
//
// why one query: the issuer of a node's membership is known only from the
// memberships themselves.
func (mod *Module) findMemberships(userID *astral.Identity) ([]*auth.SignedContract, error) {
	all, err := mod.Auth.
		SignedContracts().
		WithAction(&user.MemberAction{}).
		Find(mod.ctx)
	if err != nil {
		return nil, err
	}

	manager := func(id *astral.Identity) bool {
		return slices.ContainsFunc(all, func(c *auth.SignedContract) bool {
			return c.Issuer.IsEqual(userID) && c.Subject.IsEqual(id) &&
				len(c.HasPermit(user.ManageSwarmAction{}.ObjectType())) > 0
		})
	}
	return slices.DeleteFunc(all, func(c *auth.SignedContract) bool {
		return !c.Issuer.IsEqual(userID) && !manager(c.Issuer)
	}), nil
}

// ActiveNodeContracts returns all active memberships of the swarm of userID,
// excluding contracts whose subject or issuer has been expelled. It returns
// errBansUnknown before Run has built the ban set.
//
// why the error: no membership is known to be unbanned yet, and each caller
// reads a failed lookup as no member (IsSwarmMember).
// why the issuer: a node the user expels no longer vouches for the nodes it
// admitted (join decision 3).
func (mod *Module) ActiveNodeContracts(userID *astral.Identity) ([]*auth.SignedContract, error) {
	if !mod.bansBuilt() {
		return nil, errBansUnknown
	}

	contracts, err := mod.findMemberships(userID)
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(contracts, func(c *auth.SignedContract) bool {
		return mod.isExpelled(userID, c.Subject) || mod.isExpelled(userID, c.Issuer)
	}), nil
}

// ActiveNodes returns all nodes with an active membership from the given
// user, excluding expelled subjects.
func (mod *Module) ActiveNodes(userID *astral.Identity) (nodes []*astral.Identity) {
	nodes, _ = mod.activeNodes(userID)
	return
}

// activeNodes is ActiveNodes with the error of ActiveNodeContracts.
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

// LocalSwarm returns a list of node identities with an active membership issued by the current user
func (mod *Module) LocalSwarm() (list []*astral.Identity) {
	list, _ = mod.localSwarm()
	return
}

// localSwarm is LocalSwarm with the error of the contract query. Without an
// active contract the swarm is empty and the error is nil.
func (mod *Module) localSwarm() ([]*astral.Identity, error) {
	ac := mod.ActiveContract()
	if ac == nil {
		return nil, nil
	}

	return mod.activeNodes(mod.Identity())
}

// IsSwarmMember reports whether id is a current member of the local swarm.
//
// why: a fault in the contract lookup reports no member (fail closed); a
// lookup fault must not read as membership.
//
// note: each call reads the auth index; BenchmarkIsSwarmMember measures it.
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

// SwarmPeers returns the members of the local swarm other than this node.
func (mod *Module) SwarmPeers() []*astral.Identity {
	return slices.DeleteFunc(mod.LocalSwarm(), mod.node.Identity().IsEqual)
}

// WasOwned reports whether a user contract has been active on this node,
// including one that has since expired or been expelled.
func (mod *Module) WasOwned() bool {
	owned := mod.config.Owned.Get()
	return owned != nil && bool(*owned)
}

// recordOwnership sets the ownership history once.
//
// why at activation and not at claim: every route to an active contract, a
// join and an upgrade of a claimed node included, passes here.
func (mod *Module) recordOwnership() {
	if mod.WasOwned() {
		return
	}
	owned := astral.Bool(true)
	if err := mod.config.Owned.Set(mod.ctx, &owned); err != nil {
		mod.log.Error("recording ownership history: %v", err)
	}
}
