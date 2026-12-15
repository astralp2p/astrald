package user

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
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

// parsePowers reads the powers argument of the ops that add a node: a comma
// list of power words, empty for none. It returns them sorted, so one set of
// powers always names one join request.
func parsePowers(arg string) ([]string, error) {
	powers, err := user.ParsePowers(arg)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", usermod.ErrInvalidPowers, err)
	}
	slices.Sort(powers)
	return powers, nil
}

// powerActions returns the management action of each power word in powers,
// which parsePowers or JoinRequest.ValidPowers has validated.
func powerActions[W ~string](powers []W) []string {
	actions := make([]string, len(powers))
	for i, w := range powers {
		actions[i], _ = user.PowerAction(string(w))
	}
	return actions
}

// memberContracts returns the contracts by which swarmUser brings node into
// the swarm: the Membership, then the management contract of each of
// actions, all for requestID and until until.
//
// why one expiry: the walk reads no Membership, so a power ends with the
// Membership only because the two expire together.
func memberContracts(swarmUser, node *astral.Identity, requestID *astral.ObjectID, until astral.Time, actions []string) ([]*auth.Contract, error) {
	m, err := user.NewMembershipUntil(swarmUser, node, requestID, until)
	if err != nil {
		return nil, err
	}
	contracts := []*auth.Contract{m}
	for _, action := range actions {
		c, err := user.NewManagementContract(swarmUser, node, action, until)
		if err != nil {
			return nil, err
		}
		c.RequestID = requestID
		contracts = append(contracts, c)
	}
	return contracts, nil
}

// SetActiveContract writes the contract to the durable tree store. It validates
// up front for a synchronous error and to keep an invalid contract out of the
// store; the store is the source of truth and onActiveContractChanged reacts.
func (mod *Module) SetActiveContract(signed *auth.SignedContract) error {
	err := mod.validateActiveContract(signed)
	if err != nil {
		return err
	}

	return mod.config.ActiveContract.Set(mod.ctx, signed)
}

// errClaimed answers a claim that another claim has preceded.
var errClaimed = errors.New("the node has an active contract")

// claim stores signed, the claim Membership first and then the management
// contracts of this node, and sets the Membership as the active contract,
// unless the node has one already, then backfills SwarmState.
//
// why mu: the check and the set are one transition; two claims would each pass
// an unlocked check, and the second set would replace the first.
// why every contract before the set: a store that fails leaves the node
// unclaimed, never claimed without its management contracts.
func (mod *Module) claim(ctx *astral.Context, signed ...*auth.SignedContract) error {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	if mod.ActiveContract() != nil {
		return errClaimed
	}

	for _, sc := range signed {
		if _, err := mod.Objects.Store(ctx, mod.Objects.WriteDefault(), sc); err != nil {
			return err
		}
	}

	if err := mod.SetActiveContract(signed[0]); err != nil {
		return err
	}
	mod.backfillSwarmState(signed...)
	return nil
}

// backfillSwarmState adds the claim contracts, its Membership first, to the
// store, then every indexed membership of its user and every indexed
// relay-for contract the store admits.
//
// why: an unclaimed node's store admits nothing, while the node registers and
// indexes the apps it hosts; the claim anchors them.
// why the claim and the memberships first: a relay-for contract rests on the
// membership of its host.
// note: only at a claim, never at a load; a node claimed since the store
// exists has fed it from its claim on.
// fixme: a crash between the set of the active contract and this pass leaves
// the earlier contracts, the management contracts of the claim included, out
// of the store; a load adds only the active contract.
func (mod *Module) backfillSwarmState(claim ...*auth.SignedContract) {
	for _, sc := range claim {
		mod.addSwarmEntry(sc)
	}

	memberships, err := mod.findMemberships(claim[0].Issuer)
	if err != nil {
		mod.log.Error("find the memberships to add to the swarm state: %v", err)
	}
	relays, err := mod.Auth.SignedContracts().WithAction(&nodes.RelayForAction{}).Find(mod.ctx)
	if err != nil {
		mod.log.Error("find the relay-for contracts to add to the swarm state: %v", err)
	}
	for _, sc := range slices.Concat(memberships, relays) {
		mod.addSwarmEntry(sc)
	}
}

// ActiveContract returns the active contract from the tree store - the single
// source of truth. Nil when the node is unclaimed.
func (mod *Module) ActiveContract() *auth.SignedContract {
	return mod.config.ActiveContract.Get()
}

// Identity returns the user identity (the issuer of the active contract), not the local node identity.
func (mod *Module) Identity() *astral.Identity {
	ac := mod.ActiveContract()
	if ac == nil {
		return nil
	}
	return ac.Issuer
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

	mod.log.Info("hello, %v!", signed.Issuer)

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

// findMemberships returns the active Memberships userID issued.
//
// why the second filter: the index query matches a contract holding the
// member permit among others, and such a contract is no Membership.
func (mod *Module) findMemberships(userID *astral.Identity) ([]*auth.SignedContract, error) {
	contracts, err := mod.Auth.
		SignedContracts().
		WithIssuer(userID).
		WithAction(&user.MemberAction{}).
		Find(mod.ctx)
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(contracts, func(c *auth.SignedContract) bool {
		return !user.IsMembership(c.Contract)
	}), nil
}

// ActiveNodeContracts returns all active memberships issued by userID,
// excluding contracts whose subject has been expelled. It returns
// errBansUnknown before Run has built the ban set.
//
// why the error: no membership is known to be unbanned yet, and each caller
// reads a failed lookup as no member (IsSwarmMember).
func (mod *Module) ActiveNodeContracts(userID *astral.Identity) ([]*auth.SignedContract, error) {
	if !mod.bansBuilt() {
		return nil, errBansUnknown
	}

	contracts, err := mod.findMemberships(userID)
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(contracts, func(c *auth.SignedContract) bool {
		return mod.isExpelled(userID, c.Subject)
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

	return mod.activeNodes(ac.Issuer)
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
