package user

import (
	"errors"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

// ErrEntryNotFound answers an ID that the checked index of SwarmState does
// not hold.
var ErrEntryNotFound = errors.New("swarm state entry not found")

type opReadSwarmStateEntryArgs struct {
	ID       *astral.ObjectID
	Unparsed bool
	In       string
	Out      string
}

// OpReadSwarmStateEntry authorizes the caller under SeeSwarm, then answers
// entries of SwarmState. With an id it answers that entry. Without one it
// reads IDs until eos and answers one entry or one error per ID, in order, as
// objects.load does.
//
// why: entries come from the store's index, never from its files, so the op
// serves only entries the store has verified and admitted.
// note: before the store loads, the index is empty and every ID is not found.
func (mod *Module) OpReadSwarmStateEntry(ctx *astral.Context, q *routing.IncomingQuery, args opReadSwarmStateEntryArgs) (err error) {
	ch := q.Accept(channel.WithFormats(args.In, args.Out), channel.AllowUnparsed(args.Unparsed))
	defer ch.Close()

	if !mod.Auth.Authorize(ctx, &user.SeeSwarmAction{Action: auth.NewAction(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	if args.ID != nil {
		return ch.Send(mod.readSwarmStateEntry(args.ID))
	}

	return channel.Batch(ch, mod.readSwarmStateEntry, channel.WithContext(ctx))
}

// readSwarmStateEntry returns the entry with the ID, or ErrEntryNotFound.
func (mod *Module) readSwarmStateEntry(id *astral.ObjectID) astral.Object {
	if obj, ok := mod.swarmState.Get(id); ok {
		return obj
	}
	return astral.Err(ErrEntryNotFound)
}
