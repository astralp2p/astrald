package apphost

import (
	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opWithdrawHostedAppArgs struct {
	// Identity is the app or the mailbox whose hosted_app contract is taken back.
	Identity string `query:"required"`
	Out      string
}

// OpWithdrawHostedApp takes back, on this node, every hosted_app contract
// (HostedAppAction) issued to an app or a mailbox, and no other identity's.
// From the next authorization on this node no longer counts as the identity's
// host, and no longer attaches the contract to the identity's outgoing
// queries.
//
// why: the ten-year contract registration issues would otherwise outlive a
// removed or misbehaving app.
// note: the withdrawal is local. A copy on a sibling stays, and so do the
// identity's access tokens (apphost.delete_token).
// Spec: .ai/system/protocols/apphost/ops/apphost.withdraw_hosted_app.md
func (mod *Module) OpWithdrawHostedApp(ctx *astral.Context, q *routing.IncomingQuery, args opWithdrawHostedAppArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	// why: a withdrawal holds on this node alone, so a caller off a link has no
	// standing to make one.
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	if !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &auth.AdminManageAppsAction{Action: auth.NewAction(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	identity, err := mod.Dir.ResolveIdentity(args.Identity)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	n, err := mod.Auth.WithdrawContractsTo(identity, &apphost.HostedAppAction{})
	if err != nil {
		mod.log.Errorv(1, "error withdrawing hosted_app contract of %v: %v", identity, err)
		return ch.Send(astral.Err(err))
	}
	if n == 0 {
		return ch.Send(astral.NewError("hosted_app contract not found"))
	}

	mod.log.Logv(1, "withdrew %v hosted_app contract(s) of %v", n, identity)

	return ch.Send(&astral.Ack{})
}
