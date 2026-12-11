package nat

import (
	"github.com/astralp2p/astral-go/api/auth"
	natclient "github.com/astralp2p/astral-go/api/nat/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/core"
)

type opPunchArgs struct {
	Identity string `query:"required"`
	In       string
	Out      string
}

// OpPunch drives the initiator side of the NAT punch protocol and registers the resulting hole.
func (mod *Module) OpPunch(ctx *astral.Context, q *routing.IncomingQuery, args opPunchArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out), channel.WithInputFormat(args.In))
	defer ch.Close()

	if !mod.Auth.Authorize(ctx, &auth.AdminNetworkAction{Action: auth.NewAction(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	localIP, err := mod.getLocalIPv4()
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	target, err := mod.Dir.ResolveIdentity(args.Identity)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	mod.log.Log("starting traversal as initiator to %v", target)
	puncher, err := mod.newPuncher(nil)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	// why: the peer is asked as this node; NAT traversal runs between nodes, and
	// mod.auth.admin_network_action above decides who starts it (decided 2026-11-06).
	client := natclient.New(target, core.NewNodeClient(mod.node))
	hole, err := client.NodePunch(ctx, target, localIP, puncher, mod.reflectorFor(ctx, puncher, target))
	if err != nil {
		mod.log.Error("NAT traversal failed with %v: %v", target, err)
		puncher.Close()
		return ch.Send(astral.Err(err))
	}

	puncher.Close()

	mod.log.Info("NAT traversal succeeded with %v: %v <-> %v", target, hole.ActiveEndpoint, hole.PassiveEndpoint)

	mod.addHole(*hole, true)
	return ch.Send(hole)
}
