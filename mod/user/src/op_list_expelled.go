package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opListExpelledArgs struct {
	Out string
}

// OpListExpelled authorizes the caller under SeeSwarm, then streams the bans in
// SwarmState issued by the active swarm user, terminated by EOS.
func (mod *Module) OpListExpelled(ctx *astral.Context, q *routing.IncomingQuery, args opListExpelledArgs) (err error) {
	ch := q.Accept(channel.WithOutputFormat(args.Out))
	defer ch.Close()

	swarmUser := mod.Identity()
	if swarmUser == nil {
		return ch.Send(user.ErrNoActiveContract)
	}

	if !mod.Auth.Authorize(ctx, &user.SeeSwarmAction{Action: auth.NewAction(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	for _, se := range mod.expulsionsBy(swarmUser) {
		err = ch.Send(se)
		if err != nil {
			return ch.Send(astral.NewError(err.Error()))
		}
	}

	return ch.Send(&astral.EOS{})
}
