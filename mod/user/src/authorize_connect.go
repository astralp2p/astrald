package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// networkAuthorizers returns the handlers of the two network actions:
// AdminNetwork, and ConnectAction with its two rules.
//
// why one list: the tests register the same handlers on a real auth module, so
// a change here reaches them.
func (mod *Module) networkAuthorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*auth.AdminNetworkAction](mod.AuthorizeAdminNetwork),
		authmod.Func[*nodes.ConnectAction](mod.AuthorizeConnect),
		authmod.NodeLocal(authmod.Func[*nodes.ConnectAction](mod.AuthorizeConnectAsNetworkAdmin)),
	}
}

// AuthorizeConnect grants connectivity with this node to the user identity, to
// this node itself, and to every current node member of this node's swarm.
// AuthorizeConnectAsNetworkAdmin adds every caller AdminNetwork authorizes, so
// a caller holds ConnectAction wherever it holds AdminNetwork.
//
// why the same identities as AuthorizeAdminNetwork: ConnectAction is split out
// of AdminNetwork, and this rule keeps every identity it admits; AdminNetwork
// narrows separately.
// why this rule answers at every hop: an identity it names may delegate
// ConnectAction with a contract that names mod.nodes.connect_action.
// why this node: the NAT link strategy and session migration query this node's
// own nat and kcp ops through the default client, which calls as this node
// (core/run.go).
// why before swarm membership: a node links and punches before any user exists,
// when LocalSwarm is empty and Identity() answers nil.
// why the swarm's node members: a sibling resolves endpoints, punches, reflects,
// consumes a hole, migrates a session, and sets up the kcp listener and mapping
// on this node as itself.
// why not outsiders: the endpoints this node advertises are private to the
// user's swarm, and nodes.resolve_endpoints answers under this action.
// note: a network link or an app registration is not membership. LocalSwarm
// lists only subjects of the user's unexpelled swarm-membership contracts.
// why a zero actor is refused first: the user identity is nil on an unclaimed
// node, and Identity.IsEqual reports a zero identity equal to nil.
func (mod *Module) AuthorizeConnect(ctx *astral.Context, a *nodes.ConnectAction) bool {
	actor := a.Actor()

	if actor.IsZero() {
		return false
	}

	if actor.IsEqual(mod.Identity()) || actor.IsEqual(mod.node.Identity()) {
		return true
	}

	for _, nodeID := range mod.LocalSwarm() {
		if nodeID.IsEqual(actor) {
			return true
		}
	}

	return false
}

// AuthorizeConnectAsNetworkAdmin grants ConnectAction to a caller that
// AdminNetwork authorizes, through its handler, a contract chain or an
// external authority.
//
// why: before ConnectAction was split out, the nine ops that check it checked
// AdminNetwork. A contract matches by action type, so without this rule a
// caller whose AdminNetwork came from a contract, such as an appointed manager
// or an outsider granted mod.auth.admin_network_action, would lose those ops.
// With it no caller loses a right.
// why NodeLocal: the auth module asks it only for the caller, never for a
// contract's issuer. The walk below starts afresh at the issuer, so it would
// not check that the issuer's AdminNetwork permit allows delegation: a holder
// of an undelegable AdminNetwork permit could hand ConnectAction on. A holder
// may still pass AdminNetwork on as far as its permit allows, and the subject
// then holds ConnectAction as a caller.
// note: no recursion. The walk asks only for AdminNetwork, and neither its
// handler nor an admin_network permit leads back to ConnectAction.
// note: the walk applies the auth module's vetoes again, so a banned caller is
// refused here too.
func (mod *Module) AuthorizeConnectAsNetworkAdmin(ctx *astral.Context, a *nodes.ConnectAction) bool {
	actor := a.Actor()

	if actor.IsZero() {
		return false
	}

	return mod.Auth.Authorize(ctx, &auth.AdminNetworkAction{Action: auth.NewAction(actor)})
}
