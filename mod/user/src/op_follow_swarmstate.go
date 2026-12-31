package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

type opFollowSwarmstateArgs struct {
	Follow bool
	In     string
	Out    string
}

// OpFollowSwarmstate authorizes the caller under SeeSwarm, then streams a
// user.SwarmStateRef for each SwarmState entry, terminated by EOS. A hosted
// app, which SeeSwarm refuses for the whole swarm, gets only the entries it
// may see, each authorized with its ID, and EOS when it may see none.
// With follow, the ref of each entry added later follows the EOS until the
// caller closes the stream.
//
// why the wait for ready first: SeeSwarm needs the active contract and the
// store needs its files, which Run loads before ready; a follower that asks
// right after a start is served instead of refused.
//
// Design: https://wiki.satforge.dev/doc/sync-swarmstate-between-members-by-pulling-what-is-missing-Pj9gdsrdC0
func (mod *Module) OpFollowSwarmstate(ctx *astral.Context, q *routing.IncomingQuery, args opFollowSwarmstateArgs) (err error) {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if err := mod.waitReady(ctx); err != nil {
		return err
	}
	// why per entry only for a hosted app: the user and the members are
	// authorized once per stream, and an app, which sees only the entries that
	// concern it, once per entry.
	// why a refusal for any other caller: a member refuses a puller until it
	// learns its membership, and the puller reads the refusal to retry
	// (shouldReopen), where an eos would read as an empty set.
	whole := mod.Auth.Authorize(ctx, &user.SeeSwarmAction{Check: auth.NewCheck(q.Caller())})
	if !whole && !swarmstate.IsHostedApp(mod.swarmState, mod.Identity(), q.Caller()) {
		return ch.Send(auth.ErrNotPermitted)
	}

	ctx, cancel := ctx.WithCancel()
	defer cancel()

	// why: a follow stream has no end of its own, so it ends when the caller
	// closes the channel.
	go func() {
		ch.Drain()
		cancel()
	}()

	for id := range mod.swarmState.Scan(ctx, args.Follow) {
		switch {
		case id == nil:
			err = ch.Send(&astral.EOS{})
		case whole || mod.Auth.Authorize(ctx, &user.SeeSwarmAction{Check: auth.NewCheck(q.Caller()), EntryID: id}):
			err = ch.Send(refOf(mod.swarmState, id))
		}
		if err != nil {
			return err
		}
	}

	// why: Scan stops early only when ctx ends, and an EOS then would mark a
	// cut snapshot as whole.
	if err = ctx.Err(); err != nil {
		return err
	}
	return ch.Send(&astral.EOS{})
}

// refOf returns the ref of the entry id, which set holds.
func refOf(set swarmstate.View, id *astral.ObjectID) *user.SwarmStateRef {
	obj, _ := set.Get(id)
	return &user.SwarmStateRef{ID: id, Kind: astral.String8(obj.ObjectType())}
}
