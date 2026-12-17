package secp256k1

import (
	"crypto/ecdsa"
	"fmt"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"

	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/decred/dcrd/dcrec/secp256k1/v4"
)

type Engine struct {
	mod *Module
}

// DerivePublicKey only supports secp256k1 keys.
func (e Engine) DerivePublicKey(ctx *astral.Context, key *cryptoapi.PrivateKey) (*cryptoapi.PublicKey, error) {
	if key.Type != secp256k1api.KeyType {
		return nil, cryptomod.ErrUnsupportedKeyType
	}

	return secp256k1api.PublicKey(key), nil
}

// NewHashSigner only supports secp256k1 keys with the asn1 scheme.
func (e Engine) NewHashSigner(key *cryptoapi.PublicKey, scheme string) (cryptomod.HashSigner, error) {
	switch {
	case key.Type != secp256k1api.KeyType:
		return nil, cryptomod.ErrUnsupportedKeyType
	case scheme != "asn1":
		return nil, cryptomod.ErrUnsupportedScheme
	}

	privateKey, err := e.mod.Crypto.PrivateKey(astral.NewContext(nil), key)
	if err != nil {
		return nil, fmt.Errorf("failed to get private key: %w", err)
	}

	return secp256k1mod.NewHashSignerASN1(privateKey), nil
}

func (e Engine) VerifyHashSignature(key *cryptoapi.PublicKey, sig *cryptoapi.Signature, hash []byte) error {
	switch {
	case key.Type != secp256k1api.KeyType:
		return cryptomod.ErrUnsupportedKeyType
	case sig.Scheme != "asn1":
		return cryptomod.ErrUnsupportedScheme
	}

	publicKey, err := secp256k1.ParsePubKey(key.Key)
	if err != nil {
		return fmt.Errorf("%w: %w", cryptomod.ErrInvalidSignature, err)
	}

	if ecdsa.VerifyASN1(publicKey.ToECDSA(), hash, sig.Data) {
		return nil
	}

	return cryptomod.ErrInvalidSignature
}
