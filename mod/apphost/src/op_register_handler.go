package apphost

import (
	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/lib/paths"
)

type opRegisterHandlerArgs struct {
	Endpoint string       `query:"required"`
	Token    astral.Nonce `query:"required"`
	In       string
	Out      string
}

func (mod *Module) OpRegisterHandler(ctx *astral.Context, q *routing.IncomingQuery, args opRegisterHandlerArgs) (err error) {
	// why: read before accepting - the en-route entry naming this session is
	// dropped as soon as the query resolves.
	owner := mod.sessionOwner(q)

	ch := channel.New(q.AcceptRaw(), channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// cannot register handlers over a network
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	// why: a local caller carrying no identity is promoted to this node (core/router.go).
	if q.Caller().IsEqual(mod.node.Identity()) {
		return ch.Send(auth.ErrNotPermitted)
	}
	if !mod.Auth.Authorize(ctx, &apphost.RegisterHandlerAction{Check: auth.NewCheck(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	// why: the endpoint is dialed for every query, so a relative unix: path would name a socket
	// relative to the node's working directory.
	if err = paths.CheckAddr(args.Endpoint); err != nil {
		return ch.Send(astral.Err(err))
	}

	// add the handler
	// note: Owner is the session that registered it, and is what apphost.bind
	// matches on. Identity is who the handler answers for.
	handler := &IPCHandler{
		Identity: q.Caller(),
		Owner:    owner,
		IPCToken: args.Token,
		Endpoint: args.Endpoint,
	}

	mod.ipcHandlers.Add(handler)

	mod.log.Logv(3, "%v registered a handler at %v", q.Caller(), args.Endpoint)

	return ch.Send(&astral.Ack{})
}
