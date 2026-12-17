package user

import (
	"errors"
	"slices"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

var (
	// errIncompleteContract answers a contract that names no issuer or subject.
	errIncompleteContract = errors.New("incomplete contract")
	// errNilPermit answers a contract that holds a nil permit.
	errNilPermit = errors.New("contract holds a nil permit")
	// errHostsSwarmIdentity answers a hosted_app contract to a swarm identity.
	errHostsSwarmIdentity = errors.New("hosted_app contract to this node, the user or a member")
)

// admitToIndex is the rule of the auth index, which every path into it
// passes, the indexer included. A node-local contract enters it (isNodeLocal);
// another membership enters it once SwarmState holds it; any other contract
// enters it when SwarmState would admit it. A hosted_app contract to this
// node, the user or a member never enters it.
//
// why the anchor: an app that stores objects and a peer that pushes them reach
// the index too, and the index holds no swarm contract that SwarmState refuses.
// why the hosted_app refusal, before the node-local clause: its issuer relays
// as its subject, and no node relays as the user or a swarm node.
// note: the rule reads no clock and no other ban; the walk and the vetoes
// decide the power of an indexed contract.
func (mod *Module) admitToIndex(sc *auth.SignedContract) error {
	switch {
	case sc.IsNil() || sc.Issuer.IsZero() || sc.Subject.IsZero():
		return errIncompleteContract
	case slices.Contains(sc.Clauses, nil):
		// why: HasClause and the auth index read every permit, and the
		// indexer meets any object an app stores.
		return errNilPermit
	case mod.hostsSwarmIdentity(sc):
		return errHostsSwarmIdentity
	case mod.isNodeLocal(sc):
		return nil
	case user.IsMembership(sc.Contract):
		// why: the member set reads SwarmState alone, so no walk grants power
		// by a membership the member set does not count.
		if id, err := astral.ResolveObjectID(sc); err == nil && mod.swarmState.Has(id) {
			return nil
		}
		return swarmstate.ErrNotYet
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
// between two identities whose keys this node holds.
//
// why this node: an unclaimed node has no swarm, yet indexes the contracts of
// the apps it hosts, the manager sys.register_manager appoints among them; the
// index verifies both signatures, so this node signed each.
// why the held keys: an app or a VFS this node holds the key of grants another
// such identity part of what it holds, as a VFS shared with another app; the
// grant never leaves the identities of this node.
// note: such a contract is a path into the index outside SwarmState.
func (mod *Module) isNodeLocal(sc *auth.SignedContract) bool {
	node := mod.node.Identity()
	if sc.Issuer.IsEqual(node) || sc.Subject.IsEqual(node) {
		return true
	}
	return mod.holdsKeyOf(sc.Issuer) && mod.holdsKeyOf(sc.Subject)
}

// holdsKeyOf reports whether the key index of this node holds the private key
// of id.
func (mod *Module) holdsKeyOf(id *astral.Identity) bool {
	_, err := mod.Crypto.PrivateKeyID(secp256k1.FromIdentity(id))
	return err == nil
}

// hostsSwarmIdentity reports whether sc is a hosted_app contract to this node,
// the user or a member.
func (mod *Module) hostsSwarmIdentity(sc *auth.SignedContract) bool {
	if !grantsHostedApp(sc.Contract) {
		return false
	}
	swarmUser := mod.Identity()
	return sc.Subject.IsEqual(mod.node.Identity()) || sc.Subject.IsEqual(swarmUser) ||
		swarmstate.IsMember(mod.swarmState, swarmUser, sc.Subject)
}

// grantsHostedApp reports whether c carries a hosted_app permit.
//
// note: c must hold no nil permit; HasClause reads every permit.
func grantsHostedApp(c *auth.Contract) bool {
	return c != nil && len(c.HasClause(apphost.HostedAppAction{}.ObjectType())) > 0
}
