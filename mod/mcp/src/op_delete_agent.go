package mcp

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/mcp"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opDeleteAgentArgs struct {
	Identity string `query:"required"`
	Out      string
}

// OpDeleteAgent removes an agent: deletes its messaging participant — every
// token and grant, its alias and its mail — and its record. Identity takes an
// identity or an alias.
//
// why the row is read without asking mod/messaging, as findAgent does: a row
// whose participant messaging.delete_mailbox withdrew is one this op removes.
func (mod *Module) OpDeleteAgent(ctx *astral.Context, q *routing.IncomingQuery, args opDeleteAgentArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	// note: the action names the identity, so the name resolves first and its error answers only an authorized caller.
	agentID, err := mod.Dir.ResolveIdentity(args.Identity)
	if !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &mcp.ManageAgentAction{Check: authapi.NewCheck(q.Caller()), AgentID: agentID}) {
		return ch.Send(authapi.ErrNotPermitted)
	}
	if err != nil {
		return ch.Send(astral.NewError("unknown identity"))
	}

	row, err := mod.db.FindAgent(agentID)
	if err != nil {
		return ch.Send(astral.NewError("agent not found"))
	}

	if err = mod.deleteAgent(ctx, row); err != nil {
		return ch.Send(astral.Err(err))
	}

	mod.log.Logv(1, "deleted agent %v (%v)", row.Alias, row.Identity)

	return ch.Send(&astral.Ack{})
}
