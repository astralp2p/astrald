package auth

import (
	"fmt"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opSignContractArgs struct {
	In  string
	Out string
}

// OpSignContract reads contracts from the channel, signs each as its issuer and
// as its subject with keys the node holds, and writes back a SignedContract or
// an error per contract. A query of any origin other than local, a link's and
// MCP's included, is answered astral.ErrOriginNotAllowed.
//
// note: a command of a shell.shell session carries the session's origin, so a
// session opened over a link is answered astral.ErrOriginNotAllowed too.
func (mod *Module) OpSignContract(ctx *astral.Context, q *routing.IncomingQuery, args opSignContractArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: origins are admitted by name, so a new origin is refused until it is judged.
	switch q.Origin() {
	case "", astral.OriginLocal:
	default:
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	authCtx := authmod.WithQueryOrigin(ctx, q.Origin())

	return channel.Batch(ch, func(c *auth.Contract) astral.Object {
		if c == nil || c.Issuer.IsZero() || c.Subject.IsZero() {
			return astral.Err(auth.ErrInvalidContract)
		}

		for _, clause := range c.Clauses {
			if err := auth.ValidateClause(clause, false); err != nil {
				return astral.Err(err)
			}
		}

		// why: "authorize" and not "sign as", which setup clients read as a missing key.
		if err := mod.Crypto.AuthorizeSigner(authCtx, q.Caller(), secp256k1.FromIdentity(c.Issuer)); err != nil {
			return astral.Err(fmt.Errorf("authorize issuer: %w", err))
		}
		if err := mod.Crypto.AuthorizeSigner(authCtx, q.Caller(), secp256k1.FromIdentity(c.Subject)); err != nil {
			return astral.Err(fmt.Errorf("authorize subject: %w", err))
		}

		signed := &auth.SignedContract{Contract: c}
		if err := mod.SignContract(ctx, signed); err != nil {
			return astral.Err(err)
		}
		return signed
	})
}
