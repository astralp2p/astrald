package auth

import (
	"fmt"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opAuthorizeArgs struct {
	In  string
	Out string
}

// OpAuthorize reads one action from the channel and answers Ack when its actor may take it on this node, else
// ErrNotPermitted. It grants and stores nothing. A query of any origin other than local is answered
// astral.ErrOriginNotAllowed.
//
// note: an external authority of the action is asked while the caller waits. One that calls this op about the same
// action to answer asks itself, until its timeout ends the question.
func (mod *Module) OpAuthorize(ctx *astral.Context, q *routing.IncomingQuery, args opAuthorizeArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: origins are admitted by name, so a new origin is refused until it is judged.
	switch q.Origin() {
	case "", astral.OriginLocal:
	default:
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	if !mod.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &authapi.AskAuthorizationAction{Check: authapi.NewCheck(q.Caller())}) {
		return ch.Send(authapi.ErrNotPermitted)
	}

	action, err := ch.Receive()
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if err = checkAskable(action); err != nil {
		return ch.Send(astral.Err(err))
	}

	// why ctx without the origin: the actor made no query, so a rule that a local query passes does not pass for it.
	if !mod.Authorize(ctx, action) {
		return ch.Send(authapi.ErrNotPermitted)
	}
	return ch.Send(&astral.Ack{})
}

// checkAskable refuses an object that is not an action, a role among them.
func checkAskable(o astral.Object) error {
	if _, role := o.(authapi.Role); role {
		return fmt.Errorf("%v is a role", o.ObjectType())
	}
	if _, ok := authapi.ActorOf(o); !ok {
		return fmt.Errorf("%v is not an action", o.ObjectType())
	}
	return nil
}
