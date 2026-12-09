package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// serveObjectsAuthorizers returns the two rules of ServeObjects.
//
// why one list: the tests register the same handlers on a real auth module, so
// a change here reaches them.
func (mod *Module) serveObjectsAuthorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*auth.ServeObjectsAction](mod.AuthorizeServeObjects),
		authmod.ChainIssuer(authmod.Func[*auth.ServeObjectsAction](mod.AuthorizeServeObjectsAsIssuer)),
	}
}

// AuthorizeServeObjects allows the user identity to register as an indexer, and
// refuses every other role and every other identity.
//
// why: an indexer receives the ID of every object added to or removed from an
// indexed repository, so the default holder is the user alone.
// why this node's own identity is not in the rule, unlike authorizeUserOrNode: a
// local caller carrying no identity is promoted to it (core/router.go), so
// granting the node would let any unauthenticated local process register.
// why: a zero actor is refused first. The user identity is nil on an unclaimed
// node, and Identity.IsEqual reports a zero identity equal to nil.
// note: no identity holds the describer, finder or searcher role as itself. An
// app reaches a role through a contract chain rooted in the user, for the
// indexer role, or in this node as its issuer (AuthorizeServeObjectsAsIssuer).
func (mod *Module) AuthorizeServeObjects(ctx *astral.Context, a *auth.ServeObjectsAction) bool {
	if a.Role != auth.RoleIndexer || a.Actor().IsZero() {
		return false
	}
	return a.Actor().IsEqual(mod.Identity())
}

// AuthorizeServeObjectsAsIssuer allows this node every role as the issuer of a
// contract. serveObjectsAuthorizers registers it ChainIssuer, so it admits the
// subject of a contract this node signed and never this node as the caller.
//
// why: an app takes a role through the node→app contract its registration
// writes (mod/apphost/src/op_register.go), and the app_register policy decides
// which permits that contract carries (app registration ticket, held decision
// S10).
// why every role: the permit narrows the role at its link, and without this
// clause no chain reaches the describer, finder or searcher role.
func (mod *Module) AuthorizeServeObjectsAsIssuer(ctx *astral.Context, a *auth.ServeObjectsAction) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
