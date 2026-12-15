package user

import (
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// AuthorizeAdoptNode allows the swarm's user, this node itself and its
// appointed manager to bring a node into the swarm with user.adopt, on a
// claimed node (c4_rolepath).
//
// why the node and its manager: on a node that holds ManageSwarmAction they
// bring nodes in with the node key, and no user key signs; on any other node
// the join waits for the user's approval.
// why the user: the user's call is the approval of a Membership the user key
// issues.
// why no ManageSwarmAction holder other than this node: a holder brings nodes
// in through its own node, where it is the node; its query to another node
// arrives over a link, which user.adopt refuses (c4_origin).
// why this node, though a local caller carrying no identity is promoted to
// it (core/router.go): the apphost gate admits user.adopt only from a session
// with a token, so such a caller is a process of the node's operator.
// note: adoptNodeAuthorizer registers it NodeLocal; no contract hands it on.
func (mod *Module) AuthorizeAdoptNode(_ *astral.Context, a *user.AdoptNodeAction) bool {
	actor := a.Actor()
	return mod.ActiveContract() != nil && !actor.IsZero() &&
		(mod.authorizeUser(actor) || mod.isNodeOrManager(actor))
}

// adoptNodeAuthorizer returns AuthorizeAdoptNode as a NodeLocal handler.
//
// why NodeLocal: the appointment of the manager and the identity of this node
// are records of this node, so a chain link never reaches the clause, and a
// user contract that names mod.user.adopt_node_action gives its subject
// nothing (c4_actname; mod/auth lists the action as not requestable).
func (mod *Module) adoptNodeAuthorizer() authmod.TypedHandler {
	return authmod.NodeLocal(authmod.Func[*user.AdoptNodeAction](mod.AuthorizeAdoptNode))
}
