package apphost

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// mayManageApps reports whether principal administers this node's apps, for
// a query of origin.
//
// why: apphost.bind and apphost.cancel act on records another app owns, so an
// operator needs a way past the ownership rule to clear a stuck handler or end
// a stuck query. AdminManageApps already governs app credentials, and the user
// identity and this node hold it.
//
// note: principal is the session's authenticated identity, never q.Caller(). A
// token-less session administers nothing, so a zero principal is refused before
// the authority is asked - the core router's substitution of the node identity
// for a missing caller must not reach this.
// note: the origin decides whether the appointed manager holds the action
// (AuthorizeAdminManageApps in mod/sys).
func (mod *Module) mayManageApps(ctx *astral.Context, principal *astral.Identity, origin string) bool {
	if principal.IsZero() {
		return false
	}

	return mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, origin), &authapi.AdminManageAppsAction{
		Action: authapi.NewAction(principal),
	})
}
