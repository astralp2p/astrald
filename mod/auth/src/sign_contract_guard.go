package auth

import (
	"fmt"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
)

// authorizeContract reports whether caller may obtain c signed as both of its
// parties: the crypto signer rule applies to the issuer, then the subject.
//
// why the crypto signer rule and not one of its own: a contract signature is a
// signature under the party's key, and crypto.sign_hash already yields one
// over Contract.SignableHash. A stricter rule is bypassed there; a looser one
// is a second way to spend a key the caller does not hold.
// why no claim exception: user.bootstrap and user.join claim a node, and
// neither asks this op, so the node's own session is held to the signer rule
// like every other caller.
// why "authorize" and not "sign as": setup clients match "sign as issuer:" to
// tell a missing key from other failures, so a refusal reads apart from it.
func (mod *Module) authorizeContract(ctx *astral.Context, caller *astral.Identity, c *auth.Contract) error {
	if c == nil || c.Issuer.IsZero() || c.Subject.IsZero() {
		return auth.ErrInvalidContract
	}

	if err := mod.Crypto.AuthorizeSigner(ctx, caller, secp256k1.FromIdentity(c.Issuer)); err != nil {
		return fmt.Errorf("authorize issuer: %w", err)
	}
	if err := mod.Crypto.AuthorizeSigner(ctx, caller, secp256k1.FromIdentity(c.Subject)); err != nil {
		return fmt.Errorf("authorize subject: %w", err)
	}
	return nil
}
