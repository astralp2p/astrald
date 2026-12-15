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

var (
	// errClaimed answers a claim that another claim has preceded.
	errClaimed = errors.New("the node has an active contract")
	// errClaimChain answers a claim whose chain does not make its contracts
	// rest on one swarm user.
	errClaimChain = errors.New("the claim's chain does not anchor its contracts")
)

// claim adds chain, membership and the management contracts of this node to
// SwarmState, then writes the swarm user, then sets membership as the active
// contract, unless the node has one already. chain is what membership rests
// on when a ManageSwarmAction holder issued it, root first (c4_chain), and
// nil when the user did; the swarm user is the issuer of its root, else of
// membership (c4_user). The claim refuses contracts whose signatures fail or
// that do not rest on that user through chain alone (swarmstate.AdmitChain:
// one root issuer, the expiry nesting and MaxNodeLinks).
//
// why mu: the check and the set are one transition; two claims would each pass
// an unlocked check, and the second set would replace the first.
// why every contract before the set: a store or an add that fails leaves the
// node unclaimed, never claimed without its chain or its management
// contracts; the adds admit under claimingUser while no active contract is
// set.
// why the user before the contract: Identity reads the user only while a
// contract is set, so a crash between the two leaves no stale pairing, and
// every claim writes the user again.
// note: a contract reaches SwarmState only through Add; the hosted_app
// contracts of the apps this node registered before the claim enter it from
// mod/apphost's host_relays reactor (c8_preclaim).
func (mod *Module) claim(ctx *astral.Context, chain []*auth.SignedContract, membership *auth.SignedContract, management ...*auth.SignedContract) error {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	if mod.ActiveContract() != nil {
		return errClaimed
	}
	if err := mod.validateActiveContract(membership); err != nil {
		return err
	}

	swarmUser := membership.Issuer
	if len(chain) > 0 && !chain[0].IsNil() {
		swarmUser = chain[0].Issuer
	}
	for _, sc := range chain {
		if sc.IsNil() {
			return errClaimChain
		}
		if err := mod.Auth.VerifyContract(sc); err != nil {
			return fmt.Errorf("%w: %w", errClaimChain, err)
		}
	}
	ordered, err := swarmstate.AdmitChain(swarmUser, slices.Concat(chain, []*auth.SignedContract{membership}, management))
	if err != nil {
		return fmt.Errorf("%w: %w", errClaimChain, err)
	}

	for _, sc := range ordered {
		if _, err := mod.Objects.Store(ctx, mod.Objects.WriteDefault(), sc); err != nil {
			return err
		}
	}

	mod.claimingUser.Store(swarmUser)
	defer mod.claimingUser.Store(nil)
	for _, sc := range ordered {
		if _, err := mod.swarmState.Add(ctx, sc); err != nil {
			return fmt.Errorf("add the claim to the swarm state: %w", err)
		}
	}

	if err := mod.config.User.Set(mod.ctx, swarmUser); err != nil {
		return fmt.Errorf("save the swarm user: %w", err)
	}
	return mod.SetActiveContract(membership)
}

// ActiveContract returns the active contract from the tree store - the single
// source of truth. Nil when the node is unclaimed.
func (mod *Module) ActiveContract() *auth.SignedContract {
	return mod.config.ActiveContract.Get()
}

// Identity returns the swarm's user, not the local node identity: the root
// issuer of the active contract's chain (Config.User), or nil when the node
// has no active contract (c4_user).
//
// why the issuer as a fallback: a node claimed before Config.User existed
// holds a Membership the user issued, so its issuer is the user.
func (mod *Module) Identity() *astral.Identity {
	ac := mod.ActiveContract()
	if ac == nil {
		return nil
	}
	if u := mod.config.User.Get(); !u.IsZero() {
		return u
	}
	return ac.Issuer
}

// clearSwarmUser clears Config.User while the node has no active contract.
//
// why mu and the check: a claim that follows a leave writes the user and the
// contract under mu, maybe before the change that ended the old contract
// reaches onActiveContractChanged; clearing then would drop the new user.
func (mod *Module) clearSwarmUser() {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	if mod.ActiveContract() != nil || mod.config.User.Get().IsZero() {
		return
	}
	if err := mod.config.User.Clear(mod.ctx); err != nil {
		mod.log.Error("clearing the swarm user: %v", err)
	}
}

// onActiveContractChanged reacts to a change of the active-contract store,
// driven by Follow at startup and on every write. It keeps no copy - readers
// use ActiveContract(). A stored value that fails validation (stale, corrupt,
// or a stray write) is scrubbed so it never stays live. Each change pokes the
// reactor loop, whose observer emits the member events and links or prunes
// the siblings (observeSwarm). No contract clears the swarm user
// (clearSwarmUser), so a scrub and a leave (leaveSwarm) clear it too.
func (mod *Module) onActiveContractChanged(signed *auth.SignedContract) {
	defer mod.reactors.poke()
	if signed.IsNil() {
		mod.clearSwarmUser()
		mod.log.Info("this node runs without a user")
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
// (activeMemberships); it feeds the one-time migration
// (migrateIndexMemberships) alone.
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

// activeMemberships returns the Memberships in SwarmState that count at now
// (countsAt): in force, their subject not expelled, issued by the active user
// or by a ManageSwarmAction holder whose own contracts count within
// swarmstate.MaxNodeLinks node-issued links (child 4 read rule), in insertion
// order. It returns nothing without an active contract, and errBansUnknown
// before Run builds the ban set.
//
// why the error: no membership is known to be unbanned yet, and each caller
// reads a failed lookup as no member (IsSwarmMember).
// why the ban set and not swarmstate.Expelled: the set is built only after
// Load ends, while SwarmState before then lacks the bans still on disk.
func (mod *Module) activeMemberships(now time.Time) (found []*auth.SignedContract, err error) {
	swarmUser := mod.Identity()
	switch {
	case swarmUser == nil:
		return nil, nil
	case !mod.bansBuilt():
		return nil, errBansUnknown
	}

	swarmstate.EachMembership(mod.swarmState, swarmUser, func(sc *auth.SignedContract) bool {
		if mod.countsAt(swarmUser, sc, now, swarmstate.MaxNodeLinks) {
			found = append(found, sc)
		}
		return true
	})
	return found, nil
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
	swarmUser := mod.Identity()
	if swarmUser == nil || !swarmUser.IsEqual(userID) {
		return nil
	}
	return mod.LocalSwarm()
}

// LocalSwarm returns the nodes with a Membership that counts now
// (activeMemberships), each once, in insertion order.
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
// holds a Membership that counts now (countsAt): in force, id not expelled,
// issued by the active user or by a ManageSwarmAction holder whose own
// contracts count within swarmstate.MaxNodeLinks node-issued links. It is the
// read predicate; HeldMembership is the admission anchor.
//
// why: before Run builds the ban set it reports no member (fail closed); a
// ban not loaded yet must not read as membership.
// note: a Membership that expires at now does not count, as in the auth
// index (expires_at > now).
//
// note: each call reads the subject index of SwarmState
// (swarmstate.Memberships), and the indexes of the issuers above a
// node-issued Membership; BenchmarkIsSwarmMember measures it.
func (mod *Module) IsSwarmMember(id *astral.Identity) bool {
	swarmUser := mod.Identity()
	if id.IsZero() || swarmUser == nil || !mod.bansBuilt() {
		return false
	}
	return mod.holdsAt(swarmUser, id, memberAction, mod.now(), swarmstate.MaxNodeLinks)
}

// HeldMembership reports whether SwarmState holds a Membership to id that
// rests on the active user, issued by the user or by a ManageSwarmAction
// holder within swarmstate.MaxNodeLinks, whatever its expiry and whether or
// not id is expelled: the admission anchor (swarmstate.IsMember). It reports false on an
// unclaimed node.
//
// why no clock and no ban: admitToIndex refuses a hosted_app contract issued
// to such a node on the same anchor, so a reader that waits for that contract
// asks this, not IsSwarmMember (c8_member).
func (mod *Module) HeldMembership(id *astral.Identity) bool {
	swarmUser := mod.Identity()
	if swarmUser.IsZero() || id.IsZero() {
		return false
	}
	return swarmstate.IsMember(mod.swarmState, swarmUser, id)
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
