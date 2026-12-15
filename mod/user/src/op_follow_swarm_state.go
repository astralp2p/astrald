package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

type opFollowSwarmStateArgs struct {
	Follow bool
	In     string
	Out    string
}

// OpFollowSwarmState authorizes the caller under SeeSwarm, then streams the
// name "<kind>/<id>" of each SwarmState entry as an astral.String16 (the name
// of its file, swarmstate.Name), terminated by EOS. With follow, the name of
// each entry added later follows the EOS until the caller closes the stream.
// A member whose membership this node lacks is refused until this node holds
// it: user.introduce sends it with user.exchange_membership.
//
// why the wait for ready first: SeeSwarm needs the active contract and the
// store needs its files, which Run loads before ready; a follower that asks
// right after a start is served instead of refused.
//
// Design: https://wiki.satforge.dev/doc/sync-swarmstate-between-members-by-pulling-what-is-missing-Pj9gdsrdC0
func (mod *Module) OpFollowSwarmState(ctx *astral.Context, q *routing.IncomingQuery, args opFollowSwarmStateArgs) (err error) {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if err := mod.waitReady(ctx); err != nil {
		return err
	}
	if !mod.Auth.Authorize(ctx, &user.SeeSwarmAction{Action: auth.NewAction(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	ctx, cancel := ctx.WithCancel()
	defer cancel()

	// why: a follow stream has no end of its own, so it ends when the caller
	// closes the channel.
	go func() {
		for {
			if _, err := ch.Receive(); err != nil {
				cancel()
				return
			}
		}
	}()

	for id := range mod.swarmState.Scan(ctx, args.Follow) {
		if id == nil {
			err = ch.Send(&astral.EOS{})
		} else {
			// note: Scan lists only indexed entries, and none is removed.
			obj, _ := mod.swarmState.Get(id)
			err = ch.Send(astral.NewString16(swarmstate.Name(*id, obj)))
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
