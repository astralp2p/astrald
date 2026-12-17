package apphost

import (
	"slices"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opListTokensArgs struct {
	Identity string
	Out      string
}

// OpListTokens lists the access tokens of an identity. An omitted identity lists
// every token.
func (mod *Module) OpListTokens(ctx *astral.Context, q *routing.IncomingQuery, args opListTokensArgs) (err error) {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	var identity *astral.Identity
	if args.Identity != "" {
		identity, err = mod.Dir.ResolveIdentity(args.Identity)
		if err != nil {
			return ch.Send(astral.Err(err))
		}

		if identity.IsZero() {
			return ch.Send(astral.NewError("missing identity"))
		}
	}

	// why the manage action for a listing: a listed token is the bearer credential itself.
	if !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &apphost.ManageTokenAction{Check: authapi.NewCheck(q.Caller()), IdentityID: identity}) {
		return ch.Send(authapi.ErrNotPermitted)
	}

	// get token list
	tokens, err := mod.ListAccessTokens()
	if err != nil {
		ch.Send(astral.NewError("internal error"))
		return err
	}

	// filter tokens by identity
	if identity != nil {
		tokens = slices.DeleteFunc(tokens, func(token *apphost.AccessToken) bool {
			return !token.Identity.IsEqual(identity)
		})
	}

	for _, token := range tokens {
		err = ch.Send(token)
		if err != nil {
			return err
		}
	}

	return ch.Send(&astral.EOS{})
}
