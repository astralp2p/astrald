package apphost

import (
	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opCancelArgs struct {
	QueryID astral.Nonce `query:"required"`
	Cause   *string
	Out     string
}

// OpCancel cancels an en-route query. A session cancels the queries it launched, and a holder of CancelQueryAction
// cancels any.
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

	// note: a query this session may not cancel answers as a missing one, so a
	// caller learns nothing about the nonces other apps hold en route.
	if !found {
		return ch.Send(astral.NewError("query not found"))
	}
	// why: an entry a token-less session launched records no owner, so only the action reaches it.
	own := !enRoute.owner.IsZero() && owner.IsEqual(enRoute.owner)
	if !own && !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &apphost.CancelQueryAction{Check: auth.NewCheck(owner), QueryID: args.QueryID}) {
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
