package user

import (
	"errors"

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
	// errHostsSwarmIdentity answers a hosting contract to a swarm identity.
	errHostsSwarmIdentity = errors.New("hosting contract to this node, the user or a member")
)

// admitToIndex is the rule of the auth index, which every path into it passes, the indexer included.
// Apps and peers that push objects reach the index too, so it holds no swarm contract that SwarmState refuses.
func (mod *Module) admitToIndex(sc *auth.SignedContract) error {
	node := mod.node.Identity()
	switch {
	case sc.IsNil() || sc.Issuer.IsZero() || sc.Subject.IsZero():
		return errIncompleteContract
	// A hosting contract's issuer relays as its subject, and no node relays as the user or a swarm node.
	case len(sc.HasClause(apphost.HostedIdentityRole{}.ObjectType())) > 0 && (sc.Subject.IsEqual(node) ||
		sc.Subject.IsEqual(mod.Identity()) || swarmstate.IsMember(mod.swarmState, mod.Identity(), sc.Subject)):
		return errHostsSwarmIdentity
	// An unclaimed node has no swarm, yet indexes the contracts of the apps it hosts.
	case sc.Issuer.IsEqual(node) || sc.Subject.IsEqual(node):
		return nil
	}

	// Identities whose keys this node holds grant each other part of what they hold, as a VFS shared with an app.
	_, issuerKeyErr := mod.Crypto.PrivateKeyID(secp256k1.FromIdentity(sc.Issuer))
	_, subjectKeyErr := mod.Crypto.PrivateKeyID(secp256k1.FromIdentity(sc.Subject))
	switch {
	case issuerKeyErr == nil && subjectKeyErr == nil:
		return nil
	// The member set reads SwarmState alone, so a membership enters once SwarmState holds it.
	case user.IsMembership(sc.Contract):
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
