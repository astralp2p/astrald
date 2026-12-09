package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opFollowSwarmStateArgs struct {
	Follow bool
	Out    string
}

// OpFollowSwarmState authorizes the caller under SeeSwarm, then streams the
// IDs of the SwarmState entries, terminated by EOS. With follow, the ID of
// each entry added later follows the EOS until the caller closes the stream.
//
// Design: https://wiki.satforge.dev/doc/sync-swarmstate-between-members-by-pulling-what-is-missing-Pj9gdsrdC0
func (mod *Module) OpFollowSwarmState(ctx *astral.Context, q *routing.IncomingQuery, args opFollowSwarmStateArgs) (err error) {
	ch := q.Accept(channel.WithOutputFormat(args.Out))
	defer ch.Close()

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
			err = ch.Send(id)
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
