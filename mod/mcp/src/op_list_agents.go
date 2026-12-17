package mcp

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/mcp"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opListAgentsArgs struct {
	Out string
}

// OpListAgents streams the registered agents, tokens included, so an operator
// can recover a lost PAT. An agent whose participant mod/messaging no longer
// names is left out, and its row is dropped — see dropWithdrawn. A token that
// no longer authenticates is withheld — see liveToken.
//
// why the caller is authorized as well as the origin refused: apphost's endpoints stamp no origin,
// and an agent's PAT authenticates there, so the origin refusal alone lets an agent read every tenant's token.
func (mod *Module) OpListAgents(ctx *astral.Context, q *routing.IncomingQuery, args opListAgentsArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	if !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &mcp.ManageAgentAction{Check: authapi.NewCheck(q.Caller())}) {
		return ch.Send(authapi.ErrNotPermitted)
	}

	agents, err := mod.Agents()
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	for _, a := range agents {
		if err = ch.Send(a); err != nil {
			return err
		}
	}

	return ch.Send(&astral.EOS{})
}
