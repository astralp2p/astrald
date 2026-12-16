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
// entries of SwarmState. With an id it authorizes that entry and answers it.
// Without one it authorizes the whole swarm, reads IDs until eos and answers
// one entry or one error per ID, in order, as objects.load does.
//
// why: entries come from the store's index, never from its files, so the op
// serves only entries the store has verified and admitted.
// why the wait for ready first: SeeSwarm needs the active contract and the
// index needs the store's files, which Run loads before ready; a puller that
// asks right after a start is served instead of refused.
func (mod *Module) OpReadSwarmStateEntry(ctx *astral.Context, q *routing.IncomingQuery, args opReadSwarmStateEntryArgs) (err error) {
	ch := q.Accept(channel.WithFormats(args.In, args.Out), channel.AllowUnparsed(args.Unparsed))
	defer ch.Close()

	if err := mod.waitReady(ctx); err != nil {
		return err
	}
	if !mod.Auth.Authorize(ctx, &user.SeeSwarmAction{Action: auth.NewAction(q.Caller()), EntryID: args.ID}) {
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
