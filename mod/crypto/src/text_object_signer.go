package crypto

import (
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/astral"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
)

type TextObjectSigner struct {
	mod    *Module
	scheme string
	key    *cryptoapi.PublicKey
}

var _ cryptomod.TextObjectSigner = &TextObjectSigner{}

func (s *TextObjectSigner) SignTextObject(ctx *astral.Context, object cryptoapi.SignableTextObject) (*cryptoapi.Signature, error) {
	signer, err := s.mod.NewTextSigner(s.key, s.scheme)
	if err != nil {
		return nil, err
	}

	return signer.SignText(ctx, s.mod.formatSignableText(object))
}
