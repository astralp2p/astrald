package user

import (
	"errors"
	"slices"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

var (
	// errIncompleteContract answers a contract that names no issuer or subject.
	errIncompleteContract = errors.New("incomplete contract")
	// errNilPermit answers a contract that holds a nil permit.
	errNilPermit = errors.New("contract holds a nil permit")
	// errHostsSwarmIdentity answers a hosting contract (hosted_app or
	// host_mailbox) whose subject is this node, the swarm's user or a member:
	// no node makes one of them its app or its mailbox.
	errHostsSwarmIdentity = errors.New("hosting contract to this node, the user or a member")
	// errHostingExpelledHost answers a hosting contract whose issuer, the
	// host, the user expelled.
	errHostingExpelledHost = errors.New("hosting contract of an expelled host")
)

// admitToIndex is the rule of the auth index, which every path into it
// passes, the indexer included. A node-local contract enters it (isNodeLocal),
// unless it names a management permit; any other contract enters it when
// SwarmState would admit it. A hosting contract (hosted_app or host_mailbox)
// to this node, the swarm's user or a member never enters it, nor one whose
// issuer, the host, the user expelled.
//
// why the anchor: an app that stores objects and a peer that pushes them reach
// the index too, and the index holds no swarm contract that SwarmState refuses.
// why the hosted_app refusal: a hosted_app contract lets its issuer relay as
// its subject; no node relays as the user (authorizers ticket, decided
// 2026-12-01), nor as a node of the swarm. The guard reads the subject: the
// relay contract it replaces was issued by the app, the hosted_app contract
// is issued to it (child 10). A mailbox's hosting contract, issued by its host
// too, takes the same guards (c10_mailbox).
// why before isNodeLocal: a node holding the user key could otherwise sign a
// node-local hosted_app contract to the user and relay as the user.
// why the expelled host: the set keeps the membership of an expelled host, and
// an index rebuilt from the repository or the set must not bring back its apps;
// the index is node-local, so it may read the ban the store must not.
// why a management contract only through SwarmState: the expiry cap and the
// issuer rule hold for this node's own powers too (admitManagement). The claim
// adds its contracts to the store, so they still reach the index.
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
	case mod.hostsSwarmIdentity(sc):
		return errHostsSwarmIdentity
	case !swarmstate.NamesManagement(sc.Contract) && mod.isNodeLocal(sc):
		return nil
	case grantsHosting(sc.Contract) && mod.isBanned(sc.Issuer):
		return errHostingExpelledHost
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
// between two identities whose keys this node holds and grants no hosting.
//
// why this node: an unclaimed node has no swarm, yet indexes the contracts of
// the apps it hosts, the manager sys.register_manager appoints among them; the
// index verifies both signatures, so this node signed each.
// why the held keys: an app or a VFS this node holds the key of grants another
// such identity part of what it holds, as a VFS shared with another app; the
// grant never leaves the identities of this node.
// why no hosting contract between held keys: routing finds an app's host by
// the issuer of its hosted_app contract, so the issuer is this node or a
// member; a mailbox's hosting contract follows the same rule.
// note: such a contract is a path into the index outside SwarmState.
func (mod *Module) isNodeLocal(sc *auth.SignedContract) bool {
	node := mod.node.Identity()
	if sc.Issuer.IsEqual(node) || sc.Subject.IsEqual(node) {
		return true
	}
	return !grantsHosting(sc.Contract) && mod.holdsKeyOf(sc.Issuer) && mod.holdsKeyOf(sc.Subject)
}

// holdsKeyOf reports whether the key index of this node holds the private key
// of id.
func (mod *Module) holdsKeyOf(id *astral.Identity) bool {
	_, err := mod.Crypto.PrivateKeyID(secp256k1.FromIdentity(id))
	return err == nil
}

// hostsSwarmIdentity reports whether sc is a hosting contract (hosted_app or
// host_mailbox) to this node, the swarm's user or a member in SwarmState.
//
// security: the guard keeps a node holding the user key, or a member's key,
// from making that identity an app it relays for; the relay would then carry
// the user's, or the member's, authority to every peer.
func (mod *Module) hostsSwarmIdentity(sc *auth.SignedContract) bool {
	if !grantsHosting(sc.Contract) {
		return false
	}
	swarmUser := mod.Identity()
	return sc.Subject.IsEqual(mod.node.Identity()) || sc.Subject.IsEqual(swarmUser) ||
		swarmstate.IsMember(mod.swarmState, swarmUser, sc.Subject)
}

// grantsHosting reports whether c carries a hosting permit: hosted_app, by
// which its issuer relays for the subject, or host_mailbox, by which its
// issuer hosts the subject's mailbox.
//
// note: c must hold no nil permit; HasPermit reads every permit.
func grantsHosting(c *auth.Contract) bool {
	return grantsAppHosting(c) ||
		(c != nil && len(c.HasPermit(messaging.HostMailboxAction{}.ObjectType())) > 0)
}

// grantsAppHosting reports whether c carries a hosted_app permit.
//
// note: c must hold no nil permit; HasPermit reads every permit.
func grantsAppHosting(c *auth.Contract) bool {
	return c != nil && len(c.HasPermit(apphost.HostedAppAction{}.ObjectType())) > 0
}
