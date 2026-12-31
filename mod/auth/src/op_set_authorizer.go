package auth

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opSetAuthorizerArgs struct {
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

// OpSetAuthorizer assigns one external authorizer to an action type and,
// optionally, one actor, in place of every one they have. It answers Ack once
// the assignment is persisted and applies to the next authorization.
func (mod *Module) OpSetAuthorizer(ctx *astral.Context, q *routing.IncomingQuery, args opSetAuthorizerArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	actor, err := mod.authorizeManage(ctx, q, args.Action, args.Actor)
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

	if err = mod.SetAuthorizer(ctx, a); err != nil {
		return ch.Send(astral.Err(err))
	}

	mod.log.Logv(1, "authorizer for %v %v set to %v", args.Action, a.Actor, args.Endpoint)

	return ch.Send(&astral.Ack{})
}

// authorizeManage returns the actor that name resolves to, nil for an empty
// name, once the caller may manage the authorizers of action for that actor.
func (mod *Module) authorizeManage(ctx *astral.Context, q *routing.IncomingQuery, action, name string) (*astral.Identity, error) {
	var actor *astral.Identity
	var err error
	if name != "" {
		actor, err = mod.Dir.ResolveIdentity(name)
	}

	// note: the question names the actor, so the name resolves first and its error answers only an authorized caller.
	if !mod.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &authapi.ManageAuthorizerAction{Check: authapi.NewCheck(q.Caller()), Action: astral.String8(action), TargetID: actor}) {
		return nil, authapi.ErrNotPermitted
	}
	return actor, err
}
