package user

import (
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

type opSwarmRequestsArgs struct {
	Out string
}

// OpSwarmRequests authorizes the caller under SeeSwarm, then streams three
// objects for each request in SwarmState, in insertion order: its entry ID,
// its status at the time of the call, and the stored signed request. EOS ends
// the stream.
//
// note: before the store loads, the set is empty and the stream holds EOS
// alone.
// note: each status reads the whole set, so the op reads it once per request.
//
// Design: https://wiki.satforge.dev/doc/answer-actions-request-status-and-the-answer-op-5-8-vKOhxbyO0n
func (mod *Module) OpSwarmRequests(ctx *astral.Context, q *routing.IncomingQuery, args opSwarmRequestsArgs) (err error) {
	ch := q.Accept(channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if !mod.Auth.Authorize(ctx, &user.SeeSwarmAction{Action: auth.NewAction(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	now := time.Now()
	mod.swarmState.Each(func(id *astral.ObjectID, obj astral.Object) bool {
		status, statusErr := swarmstate.Status(mod.swarmState, id, now)
		if statusErr != nil {
			// note: the entry is not a request.
			return true
		}
		for _, o := range []astral.Object{id, &status, obj} {
			if err = ch.Send(o); err != nil {
				return false
			}
		}
		return true
	})
	if err != nil {
		return err
	}
	return ch.Send(&astral.EOS{})
}
