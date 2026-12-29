package sys

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opDeviceArgs struct {
	Out string
}

// OpDevice streams the device facts, as the service sys offers them.
//
// why no action: see OpBattery.
// Spec: .ai/system/protocols/sys/ops/sys.device.md
func (mod *Module) OpDevice(_ *astral.Context, q *routing.IncomingQuery, args opDeviceArgs) error {
	ch := q.Accept(channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	for _, fact := range mod.device.Facts() {
		if err := ch.Send(fact); err != nil {
			return err
		}
	}
	return ch.Send(&astral.EOS{})
}
