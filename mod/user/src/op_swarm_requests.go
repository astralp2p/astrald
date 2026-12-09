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
// note: the op takes no filter. It lists every request whatever its status,
// and the router skips an argument the op does not declare, such as all.
//
// Design: https://wiki.satforge.dev/doc/answer-actions-request-status-and-the-answer-op-5-8-vKOhxbyO0n
func (mod *Module) OpSwarmRequests(ctx *astral.Context, q *routing.IncomingQuery, args opSwarmRequestsArgs) (err error) {
	ch := q.Accept(channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if !mod.Auth.Authorize(ctx, &user.SeeSwarmAction{Action: auth.NewAction(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	swarmstate.EachRequest(mod.swarmState, time.Now(), func(id *astral.ObjectID, status user.RequestStatus, obj astral.Object) bool {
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
