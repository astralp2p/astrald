package nat

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nat"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opNodePunchArgs struct {
	Out string
}

// OpNodePunch runs the passive (participant) side of the NAT punch protocol, responding to an initiator's offer.
func (mod *Module) OpNodePunch(ctx *astral.Context, q *routing.IncomingQuery, args opNodePunchArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if !mod.Auth.Authorize(ctx, &nodes.ConnectAction{Action: auth.NewAction(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	// why: the initiator learns that this node does not traverse NAT from this
	// refusal; it holds no permission to discover the nat service here.
	if !mod.enabled.Load() {
		return ch.Send(nat.ErrDisabled)
	}

	localIP, err := mod.getLocalIPv4()
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	mod.log.Log("starting traversal as participant with %v", q.Caller())
	proto := nat.NewPunchProtocol(ctx.Identity(), q.Caller(), localIP)

	err = ch.Switch(
		proto.ExpectSignal(nat.PunchSignalTypeOffer, proto.OnOffer),
		channel.PassErrors,
		channel.WithContext(ctx),
	)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	puncher, err := mod.newPuncher(proto.Session)
	if err != nil {
		return err
	}

	defer func() {
		if err != nil {
			puncher.Close()
		}
	}()

	localPort, err := puncher.Open()
	if err != nil {
		return err
	}
	// note: a failed reflection leaves the local endpoint advertised; the
	// any-port receive still lets a public initiator punch to it.
	if err := proto.Announce(ctx, localPort, mod.reflectorFor(ctx, puncher, q.Caller())); err != nil {
		mod.log.Logv(1, "reflection for the punch with %v failed: %v", q.Caller(), err)
	}

	if err = ch.Send(proto.AnswerSignal()); err != nil {
		return err
	}

	err = ch.Switch(
		proto.ExpectSignal(nat.PunchSignalTypeReady, nil),
		channel.PassErrors,
		channel.WithContext(ctx),
	)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	if err = ch.Send(proto.GoSignal()); err != nil {
		return err
	}

	result, err := puncher.HolePunch(ctx, proto.PeerIP, int(proto.PeerPort))
	if err != nil {
		return err
	}

	proto.SetPunchResult(result)

	err = ch.Switch(
		proto.ExpectSignal(nat.PunchSignalTypeResult, proto.OnResult),
		channel.PassErrors,
		channel.WithContext(ctx),
	)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	if err = ch.Send(proto.ResultSignal()); err != nil {
		return err
	}

	puncher.Close()

	mod.log.Info("NAT traversal succeeded with %v: %v <-> %v", q.Caller(), proto.Hole.ActiveEndpoint, proto.Hole.PassiveEndpoint)

	mod.addHole(proto.Hole, false)
	return nil
}
