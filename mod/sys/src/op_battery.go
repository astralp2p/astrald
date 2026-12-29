package sys

import (
	"github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opBatteryArgs struct {
	Out string
}

// OpBattery answers the battery of the device, as the service sys offers it.
//
// why no action: a local caller asks about the device it runs on. A caller on
// another device reads the service, which has the visibility rules.
// Spec: .ai/system/protocols/sys/ops/sys.battery.md
func (mod *Module) OpBattery(_ *astral.Context, q *routing.IncomingQuery, args opBatteryArgs) error {
	ch := q.Accept(channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	power := mod.device.Power()
	if !power.HasBattery() {
		return ch.Send(sys.ErrNoBattery)
	}
	return ch.Send(&power.Battery)
}
