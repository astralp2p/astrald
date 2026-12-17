package crypto

import (
	"github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/astral"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
)

// AuthorizeSigner reports whether caller may obtain a signature under signerKey: its own, or one it may sudo to.
//
// why the node's own key is refused on the self branch: a caller-less local query arrives as the node identity.
// A caller holding a shell.SudoAction for the node still signs.
func (mod *Module) AuthorizeSigner(ctx *astral.Context, caller *astral.Identity, signerKey *cryptoapi.PublicKey) error {
	signerID := secp256k1.Identity(signerKey)
	if signerID == nil {
		return cryptomod.ErrForeignKey
	}

	if signerID.IsEqual(caller) {
		if signerID.IsEqual(mod.node.Identity()) {
			return cryptomod.ErrNodeKeyNotSignable
		}
		return nil
	}

	if mod.Auth.Authorize(ctx, &shell.SudoAction{Check: auth.NewCheck(caller), AsID: signerID}) {
		return nil
	}

	return cryptomod.ErrForeignKey
}
