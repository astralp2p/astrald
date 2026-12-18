package sys

import (
	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opRegisterManagerArgs struct {
	In  string
	Out string
}

// OpRegisterManager provisions an App identity, as apphost.register does, and
// appoints it the node's manager. It answers the access token, or
// sysapi.ErrNotFresh on a node that is not fresh. The appointment is recorded
// last, so a failure before it leaves the node fresh.
//
// No action guards this op: only a fresh node answers, and its first caller
// becomes the manager with the ContractPermits it asks for.
// Spec: .ai/system/protocols/sys/ops/sys.register_manager.md
func (mod *Module) OpRegisterManager(ctx *astral.Context, query *routing.IncomingQuery, args opRegisterManagerArgs) error {
	ch := channel.New(query.AcceptRaw(), channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: identities minted over a link are indistinguishable from local apps.
	if query.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(query.Origin()))
	}

	var req *sys.RegisterManagerRequest
	if err := ch.Switch(channel.Expect(&req), channel.FailOnEOF()); err != nil {
		return ch.Send(astral.Err(err))
	}

	token, err := mod.appointManager(ctx, req)
	if err != nil {
		mod.log.Logv(1, "manager appointment refused: %v", err)
		return ch.Send(astral.Err(err))
	}

	mod.log.Log("appointed manager %v", token.Identity)
	return ch.Send(token)
}

// appointManager provisions the manager and records the appointment while no
// other appointment runs.
func (mod *Module) appointManager(ctx *astral.Context, req *sys.RegisterManagerRequest) (*apphost.AccessToken, error) {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	if mod.NodeState(ctx) != user.StateFresh {
		return nil, sys.ErrNotFresh
	}

	token, err := mod.apps.ProvisionApp(ctx, req.ContractPermits)
	if err != nil {
		return nil, err
	}

	if err = mod.appointment.Manager.Set(ctx, token.Identity); err != nil {
		return nil, err
	}
	return token, nil
}
