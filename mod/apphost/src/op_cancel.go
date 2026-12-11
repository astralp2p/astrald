package apphost

/*
	op cancel cancels an en route query
*/

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opCancelArgs struct {
	QueryID astral.Nonce `query:"required"`
	Cause   *string
	Out     string
}

// OpCancel cancels an en-route query.
//
// why: no named action guards this op; a session cancels only queries it
// launched, and a holder of mod.auth.admin_manage_apps_action cancels any
// (mayCancel).
func (mod *Module) OpCancel(ctx *astral.Context, q *routing.IncomingQuery, args opCancelArgs) (err error) {
	// why: both lookups run before accepting - accepting resolves this query and
	// drops the en-route entry that names the session behind it.
	owner := mod.sessionOwner(q)
	enRoute, found := mod.enRoute.Get(args.QueryID)

	ch := q.Accept(channel.WithOutputFormat(args.Out))
	defer ch.Close()

	// why: a caller off a link has no guest session behind it. apphost.bind and
	// apphost.register_handler refuse the origin outright.
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	allowed := found && mod.mayCancel(ctx, owner, enRoute, q.Origin())

	// note: a query this session may not cancel answers as a missing one, so a
	// caller learns nothing about the nonces other apps hold en route.
	if !allowed {
		return ch.Send(astral.NewError("query not found"))
	}

	if args.Cause == nil || len(*args.Cause) == 0 {
		enRoute.cancel(nil)
	} else {
		enRoute.cancel(astral.NewError(*args.Cause))
	}

	mod.log.Logv(2, "cancelled query %v", args.QueryID)

	return ch.Send(&astral.Ack{})
}

// mayCancel reports whether principal may cancel the en-route entry, for a
// query of origin.
//
// why: an entry launched by a token-less session records no owner, and no
// session proves it launched that entry. Only the administrative path reaches it.
func (mod *Module) mayCancel(ctx *astral.Context, principal *astral.Identity, e *queryEnRoute, origin string) bool {
	if !e.owner.IsZero() && principal.IsEqual(e.owner) {
		return true
	}

	return mod.mayManageApps(ctx, principal, origin)
}
