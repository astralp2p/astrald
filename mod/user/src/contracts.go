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
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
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

// claim stores membership and the management contracts of this node, then
// sets membership as the active contract, unless the node has one already,
// and backfills SwarmState.
//
// why mu: the check and the set are one transition; two claims would each pass
// an unlocked check, and the second set would replace the first.
// why every contract before the set: a store that fails leaves the node
// unclaimed, never claimed without its management contracts.
func (mod *Module) claim(ctx *astral.Context, membership *auth.SignedContract, management ...*auth.SignedContract) error {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	if mod.ActiveContract() != nil {
		return errClaimed
	}

	for _, sc := range slices.Concat([]*auth.SignedContract{membership}, management) {
		if _, err := mod.Objects.Store(ctx, mod.Objects.WriteDefault(), sc); err != nil {
			return err
		}
	}

	if err := mod.SetActiveContract(membership); err != nil {
		return err
	}
	mod.backfillSwarmState(membership, management)
	return nil
}

// backfillSwarmState adds the claim membership and the management contracts
// of this node to the store, then every indexed membership of its user and
// every indexed hosted_app contract this node issued that the store admits.
//
// why: an unclaimed node's store admits nothing, while the node registers and
// indexes the apps it hosts; the claim anchors them.
// why the claim and the memberships first: a hosted_app contract rests on the
// membership of its host, its issuer.
// why this node's only: the hosted_app contract of another host comes from
// that host (onContractIndexed).
// note: only at a claim, never at a load; a node claimed since the store
// exists has fed it from its claim on.
// fixme: a crash between the set of the active contract and this pass leaves
// the earlier contracts, the management contracts of the claim included, out
// of the store; a load adds only the active contract.
func (mod *Module) backfillSwarmState(claim *auth.SignedContract, management []*auth.SignedContract) {
	mod.addSwarmEntry(claim)
	for _, sc := range management {
		mod.addSwarmEntry(sc)
	}

	memberships, err := mod.indexedMemberships(claim.Issuer)
	if err != nil {
		mod.log.Error("find the memberships to add to the swarm state: %v", err)
	}
	hosted, err := mod.Auth.SignedContracts().WithIssuer(mod.node.Identity()).WithAction(&apphost.HostedAppAction{}).Find(mod.ctx)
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

// indexedMemberships returns the Memberships userID issued that the auth
// index holds in force.
//
// why the second filter: the index query matches a contract holding the
// member permit among others, and such a contract is no Membership.
// note: no reader of the members uses it, they read SwarmState
// (activeMemberships); it feeds the claim backfill and the one-time
// migration (migrateIndexMemberships) alone.
func (mod *Module) indexedMemberships(userID *astral.Identity) ([]*auth.SignedContract, error) {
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

// activeMemberships returns the Memberships in SwarmState that the active
// user issued, in force at now (inForce), in insertion order. It returns
// nothing without an active contract, and errBansUnknown before Run builds
// the ban set.
//
// why the error: no membership is known to be unbanned yet, and each caller
// reads a failed lookup as no member (IsSwarmMember).
// why the ban set and not swarmstate.Expelled: the set is built only after
// Load ends, while SwarmState before then lacks the bans still on disk.
func (mod *Module) activeMemberships(now time.Time) (found []*auth.SignedContract, err error) {
	ac := mod.ActiveContract()
	switch {
	case ac == nil:
		return nil, nil
	case !mod.bansBuilt():
		return nil, errBansUnknown
	}

	swarmstate.EachMembership(mod.swarmState, ac.Issuer, func(sc *auth.SignedContract) bool {
		if mod.inForce(sc, now) {
			found = append(found, sc)
		}
		return true
	})
	return found, nil
}

// inForce reports whether the Membership sc counts at now: it expires after
// now and its issuer has not banned its subject.
//
// note: a Membership that expires at now does not count, as in the auth
// index (expires_at > now).
func (mod *Module) inForce(sc *auth.SignedContract, now time.Time) bool {
	return now.Before(sc.ExpiresAt.Time()) && !mod.isExpelled(sc.Issuer, sc.Subject)
}

// ActiveNodeContracts returns the Memberships of the local swarm in force now
// (activeMemberships).
func (mod *Module) ActiveNodeContracts() ([]*auth.SignedContract, error) {
	return mod.activeMemberships(mod.now())
}

// ActiveNodes returns the nodes of the local swarm (LocalSwarm) when userID is
// the active user, and nil for any other user.
//
// why nil: SwarmState holds the swarm of the active user alone, so this node
// knows no members of another user.
func (mod *Module) ActiveNodes(userID *astral.Identity) []*astral.Identity {
	ac := mod.ActiveContract()
	if ac == nil || !ac.Issuer.IsEqual(userID) {
		return nil
	}
	return mod.LocalSwarm()
}

// LocalSwarm returns the nodes with a Membership in force issued by the
// current user, each once, in insertion order.
func (mod *Module) LocalSwarm() (list []*astral.Identity) {
	list, _ = mod.localSwarm()
	return
}

// localSwarm is LocalSwarm with the error of activeMemberships. Without an
// active contract the swarm is empty and the error is nil.
//
// why each once: a renewal gives a member a second Membership in force.
func (mod *Module) localSwarm() (nodes []*astral.Identity, err error) {
	if mod.ActiveContract() == nil {
		return nil, nil // why first: an unclaimed node reads no clock
	}
	contracts, err := mod.activeMemberships(mod.now())
	if err != nil {
		// note: errBansUnknown is expected while the node starts; the caller
		// reads it as no member.
		return nil, err
	}

	for _, c := range contracts {
		if !slices.ContainsFunc(nodes, c.Subject.IsEqual) {
			nodes = append(nodes, c.Subject)
		}
	}
	return nodes, nil
}

// IsSwarmMember reports whether id is a current member of the local swarm: it
// holds a Membership in force (inForce) that the active user issued.
//
// why: before Run builds the ban set it reports no member (fail closed); a
// ban not loaded yet must not read as membership.
//
// note: each call reads the subject index of SwarmState
// (swarmstate.Memberships); BenchmarkIsSwarmMember measures it.
func (mod *Module) IsSwarmMember(id *astral.Identity) bool {
	ac := mod.ActiveContract()
	if id.IsZero() || ac == nil || !mod.bansBuilt() {
		return false
	}
	now := mod.now()
	return slices.ContainsFunc(swarmstate.Memberships(mod.swarmState, ac.Issuer, id), func(sc *auth.SignedContract) bool {
		return mod.inForce(sc, now)
	})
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
