package secp256k1

import (
	"crypto/ecdsa"
	"crypto/rand"
	"fmt"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"

	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/decred/dcrd/dcrec/secp256k1/v4"
)

// SignASN1 produces an ASN.1-encoded ECDSA signature over hash.
// Rejects keys whose type is not KeyType.
func SignASN1(key *cryptoapi.PrivateKey, hash []byte) (*cryptoapi.Signature, error) {
	switch {
	case key.Type != secp256k1api.KeyType:
		return nil, cryptomod.ErrUnsupportedKeyType
	}

	sig, err := ecdsa.SignASN1(
		rand.Reader,
		secp256k1.PrivKeyFromBytes(key.Key).ToECDSA(),
		hash,
	)
	if err != nil {
		return nil, err
	}

	return &cryptoapi.Signature{
		Scheme: "asn1",
		Data:   sig,
	}, nil
}

// VerifyASN1 checks an ASN.1-encoded ECDSA signature over hash.
// Accepts only KeyType keys and the "asn1" scheme; returns ErrInvalidSignature on mismatch.
func VerifyASN1(key *cryptoapi.PublicKey, hash []byte, sig *cryptoapi.Signature) error {
	switch {
	case key.Type != secp256k1api.KeyType:
		return cryptomod.ErrUnsupportedKeyType
	case sig.Scheme != "asn1":
		return cryptomod.ErrUnsupportedScheme
	}

	// parse the key
	pkey, err := secp256k1.ParsePubKey(key.Key)
	if err != nil {
		return fmt.Errorf("%w: %w", cryptomod.ErrInvalidSignature, err)
	}

	// verify sig
	if ecdsa.VerifyASN1(pkey.ToECDSA(), hash, sig.Data) {
		return nil
	}

	return cryptomod.ErrInvalidSignature
}
