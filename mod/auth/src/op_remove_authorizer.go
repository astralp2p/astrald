package auth

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opRemoveAuthorizerArgs struct {
	// Action is the action object type of the assignment.
	Action string `query:"required"`
	// Actor is the identity or alias of an actor-specific assignment. Empty
	// removes the action-wide one.
	Actor string
	// Endpoint names the one authorizer to remove. Empty removes every one of the
	// action and actor.
	Endpoint string
	In       string
	Out      string
}

// OpRemoveAuthorizer removes the external authorizer assignments for an action
// type and, optionally, one actor, or the one that names an endpoint. It answers
// Ack once the removal is persisted. Removing an actor's last assignment makes the
// action-wide ones apply to it again.
func (mod *Module) OpRemoveAuthorizer(ctx *astral.Context, q *routing.IncomingQuery, args opRemoveAuthorizerArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	actor, err := mod.authorizeManage(ctx, q, args.Action, args.Actor)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	if err = mod.RemoveAuthorizer(ctx, args.Action, actor, args.Endpoint); err != nil {
		return ch.Send(astral.Err(err))
	}

	mod.log.Logv(1, "authorizer %q for %v %v removed", args.Endpoint, args.Action, actor)

	return ch.Send(&astral.Ack{})
}
