package auth

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opAddAuthorizerArgs struct {
	// Action is the action object type, e.g. mod.objects.read_object_action.
	Action string `query:"required"`
	// Endpoint is an http(s):// URL or astral://<identity-or-alias>:<op>.
	Endpoint string `query:"required"`
	// Actor is the identity or alias the assignment answers for. Empty makes it
	// action-wide.
	Actor string
	// Timeout bounds one question. Zero takes the default.
	Timeout astral.Duration
	// Token is the bearer token for an http endpoint.
	Token string
	In    string
	Out   string
}

// OpAddAuthorizer adds an external authorizer assignment for an action type and,
// optionally, one actor, beside those they have. It replaces the one that names
// the same endpoint. It answers Ack once the assignment is persisted and applies
// to the next authorization.
func (mod *Module) OpAddAuthorizer(ctx *astral.Context, q *routing.IncomingQuery, args opAddAuthorizerArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// note: the action names the actor, so the name resolves first and its error answers only an authorized caller.
	var actor *astral.Identity
	var err error
	if args.Actor != "" {
		actor, err = mod.Dir.ResolveIdentity(args.Actor)
	}

	if !mod.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &authapi.ManageAuthorizerAction{Check: authapi.NewCheck(q.Caller()), Action: astral.String8(args.Action), TargetID: actor}) {
		return ch.Send(authapi.ErrNotPermitted)
	}
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	a := &authapi.AuthorizerAssignment{
		Action:     astral.String8(args.Action),
		Actor:      actor,
		Endpoint:   astral.String8(args.Endpoint),
		Timeout:    args.Timeout,
		TokenValue: astral.String8(args.Token),
	}

	if err = mod.AddAuthorizer(ctx, a); err != nil {
		return ch.Send(astral.Err(err))
	}

	mod.log.Logv(1, "authorizer for %v %v added: %v", args.Action, a.Actor, args.Endpoint)

	return ch.Send(&astral.Ack{})
}
