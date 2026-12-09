package sys

import (
	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/sys"
)

type opRegisterManagerArgs struct {
	In  string
	Out string
}

// OpRegisterManager provisions a brand-new App identity, as apphost.register
// does, and appoints it the node's manager. The op reads one
// mod.sys.register_manager_request after accept. The node writes the manager
// record last and answers the access token.
//
// A request that names Policies answers sys.ErrPoliciesRemoved: the manager
// binds no policy delegate. A node that is not fresh answers
// sysapi.ErrNotFresh.
// Spec: .ai/system/protocols/sys/ops/sys.register_manager.md
//
// why the record last: a failure before it leaves the node fresh.
// why: no named action guards this op, by decision (2026-11-06); only a fresh
// node answers, and its first caller becomes the manager with the permits it
// asks for, within authmod.RequestablePermit, which ProvisionApp applies, and
// with sudo allowed.
func (mod *Module) OpRegisterManager(ctx *astral.Context, query *routing.IncomingQuery, args opRegisterManagerArgs) error {
	ch := channel.New(query.AcceptRaw(), channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: identities minted over a link are indistinguishable from local apps.
	if query.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(query.Origin()))
	}

	var req *sysapi.RegisterManagerRequest
	if err := ch.Switch(channel.Expect(&req), channel.FailOnEOF()); err != nil {
		return ch.Send(astral.Err(err))
	}
	if err := validateManagerRequest(req); err != nil {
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
func (mod *Module) appointManager(ctx *astral.Context, req *sysapi.RegisterManagerRequest) (*apphostapi.AccessToken, error) {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	if mod.NodeState(ctx) != user.StateFresh {
		return nil, sysapi.ErrNotFresh
	}

	// why allowSudo: the manager keeps mod.auth.sudo_action (chain decision 4,
	// proposed); every other action of the deny-list is refused to it.
	token, err := mod.apps.ProvisionApp(ctx, req.GrantPermits, req.ContractPermits, true)
	if err != nil {
		return nil, err
	}

	if err = mod.appointment.Manager.Set(ctx, token.Identity); err != nil {
		return nil, err
	}
	return token, nil
}

// validateManagerRequest refuses a request that names Policies.
//
// note: ProvisionApp refuses an invalid or denied permit before it writes
// anything.
func validateManagerRequest(req *sysapi.RegisterManagerRequest) error {
	// why: the wire type still carries Policies; a request that names one
	// fails instead of being dropped silently.
	if len(req.Policies) > 0 {
		return sys.ErrPoliciesRemoved
	}
	return nil
}
