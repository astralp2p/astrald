package user

import (
	"errors"
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

var (
	// errIncompleteContract answers a contract that names no issuer or subject.
	errIncompleteContract = errors.New("incomplete contract")
	// errNilPermit answers a contract that holds a nil permit.
	errNilPermit = errors.New("contract holds a nil permit")
	// errRelayForSwarmIdentity answers a relay-for contract that this node,
	// the swarm's user or a member issued.
	errRelayForSwarmIdentity = errors.New("relay-for contract issued by this node, the user or a member")
	// errRelayForExpelledHost answers a relay-for contract whose subject, the
	// app's host, the user expelled.
	errRelayForExpelledHost = errors.New("relay-for contract of an expelled host")
)

// admitToIndex is the rule of the auth index, which every path into it
// passes, the indexer included. A node-local contract enters it (isNodeLocal);
// any other contract enters it when SwarmState would admit it. A relay-for
// contract that this node, the swarm's user or a member issued never enters it,
// nor one whose host the user expelled.
//
// why the anchor: an app that stores objects and a peer that pushes them reach
// the index too, and the index holds no swarm contract that SwarmState refuses.
// why the relay-for refusal: a relay-for contract lets its subject relay as
// its issuer; no node relays as the user (authorizers ticket, decided
// 2026-12-01), nor as a node of the swarm.
// why the expelled host: the set keeps the membership of an expelled host, and
// an index rebuilt from the repository or the set must not bring back its apps;
// the index is node-local, so it may read the ban the store must not.
// note: the rule reads no clock and no other ban; the walk and the vetoes
// decide the power of an indexed contract.
func (mod *Module) admitToIndex(sc *auth.SignedContract) error {
	switch {
	case sc.IsNil() || sc.Issuer.IsZero() || sc.Subject.IsZero():
		return errIncompleteContract
	case slices.Contains(sc.Permits, nil):
		// why: HasPermit and the auth index read every permit, and the
		// indexer meets any object an app stores.
		return errNilPermit
	case mod.relaysForSwarmIdentity(sc):
		return errRelayForSwarmIdentity
	case mod.isNodeLocal(sc):
		return nil
	case grantsRelayFor(sc.Contract) && mod.isBanned(sc.Subject):
		return errRelayForExpelledHost
	}

	switch mod.admitSwarmEntry(mod.swarmState, sc) {
	case swarmstate.Accept:
		return nil
	case swarmstate.NotYet:
		return swarmstate.ErrNotYet
	}
	return swarmstate.ErrRejected
}

// isNodeLocal reports whether this node issued or received sc, or sc passes
// between two identities whose keys this node holds and grants no relay-for.
//
// why this node: an unclaimed node has no swarm, yet indexes the contracts of
// the apps it hosts, the manager sys.register_manager appoints among them; the
// index verifies both signatures, so this node signed each.
// why the held keys: an app or a VFS this node holds the key of grants another
// such identity part of what it holds, as a VFS shared with another app; the
// grant never leaves the identities of this node.
// why no relay-for between held keys: routing finds an app's host by the
// subject of its relay-for contract, so the subject is this node or a member.
// note: such a contract is a path into the index outside SwarmState.
func (mod *Module) isNodeLocal(sc *auth.SignedContract) bool {
	node := mod.node.Identity()
	if sc.Issuer.IsEqual(node) || sc.Subject.IsEqual(node) {
		return true
	}
	return !grantsRelayFor(sc.Contract) && mod.holdsKeyOf(sc.Issuer) && mod.holdsKeyOf(sc.Subject)
}

// holdsKeyOf reports whether the key index of this node holds the private key
// of id.
func (mod *Module) holdsKeyOf(id *astral.Identity) bool {
	_, err := mod.Crypto.PrivateKeyID(secp256k1.FromIdentity(id))
	return err == nil
}

// relaysForSwarmIdentity reports whether sc is a relay-for contract that this
// node, the swarm's user or a member in SwarmState issued.
func (mod *Module) relaysForSwarmIdentity(sc *auth.SignedContract) bool {
	if !grantsRelayFor(sc.Contract) {
		return false
	}
	swarmUser := mod.Identity()
	return sc.Issuer.IsEqual(mod.node.Identity()) || sc.Issuer.IsEqual(swarmUser) ||
		swarmstate.IsMember(mod.swarmState, swarmUser, sc.Issuer)
}

// AdmitRelayContract is the rule for a relay-for contract a peer delivers, by
// push or by fetch (astral-docs topics/app-routing.md, Reach). A relay-for
// contract is any contract with a relay-for permit, alone or beside other
// permits. It answers nil for any other contract: those keep their own rules.
//
// A relay-for contract is admitted when its subject is this node or a member of
// the local swarm, both signatures verify, and it has not expired. A non-nil
// sender delivered the contract and must be a member too.
//
// note: the auth index applies admitToIndex on top of it.
// why the subject need not be the sender: any member may forward the contracts
// of the others, so a new member learns the swarm's apps from its first link.
// why a relay-for permit beside others counts: routing finds hosts by the
// relay-for permit alone (apphost PreprocessQuery), so such a contract routes too.
func (mod *Module) AdmitRelayContract(sender *astral.Identity, sc *auth.SignedContract) error {
	if sc.IsNil() || !grantsRelayFor(sc.Contract) {
		return nil
	}

	if sc.Issuer.IsZero() || sc.Subject.IsZero() {
		return errIncompleteContract
	}

	self := sc.Subject.IsEqual(mod.node.Identity())
	// why: the bans live in SwarmState, which Run loads after the auth indexer
	// starts, and a contract the index takes outlives the start; the load
	// indexes the relay-for contracts SwarmState holds once the bans are known.
	if !mod.bansBuilt() && (!self || sender != nil) {
		return errBansUnknown
	}

	// note: LocalSwarm leaves out expelled nodes, and is empty when its query fails.
	swarm := mod.LocalSwarm()

	if !self && !slices.ContainsFunc(swarm, sc.Subject.IsEqual) {
		return errors.New("subject is not a swarm member")
	}

	if sender != nil && !slices.ContainsFunc(swarm, sender.IsEqual) {
		return errors.New("sender is not a swarm member")
	}

	if err := mod.Auth.VerifyContract(sc); err != nil {
		return err
	}

	if sc.ExpiresAt.Time().Before(time.Now()) {
		return auth.ErrContractExpired
	}

	return nil
}

// grantsRelayFor reports whether c carries a relay-for permit.
//
// note: c must hold no nil permit; HasPermit reads every permit.
func grantsRelayFor(c *auth.Contract) bool {
	return c != nil && len(c.HasPermit(nodes.RelayForAction{}.ObjectType())) > 0
}
