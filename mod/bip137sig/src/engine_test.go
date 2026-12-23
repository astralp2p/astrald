package src

import (
	"bytes"
	"errors"
	"testing"

	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/btcsuite/btcd/btcec/v2"
)

// note: any cryptomod.Module method other than PrivateKey panics on the nil embedded interface.
type privateKeyStore struct {
	cryptomod.Module
	key *cryptoapi.PrivateKey
	err error
}

func (s *privateKeyStore) PrivateKey(*astral.Context, *cryptoapi.PublicKey) (*cryptoapi.PrivateKey, error) {
	return s.key, s.err
}

func engineWithStore(store *privateKeyStore) Engine {
	return Engine{mod: &Module{Deps: Deps{Crypto: store}}}
}

func TestEngineNewTextSignerWrapsPrivateKeyLookupError(t *testing.T) {
	errX := errors.New("store is closed")
	pub := secp256k1.PublicKey(secp256k1.New())

	signer, err := engineWithStore(&privateKeyStore{err: errX}).NewTextSigner(pub, cryptoapi.SchemeBIP137)
	if signer != nil || !errors.Is(err, errX) {
		t.Fatalf("NewTextSigner = %v, %v; want nil, an error wrapping %v", signer, err, errX)
	}

	if want := "failed to get private key: " + errX.Error(); err.Error() != want {
		t.Fatalf("NewTextSigner err = %q; want %q", err.Error(), want)
	}
}

func TestEngineNewTextSignerRejectsInvalidPublicKeyLength(t *testing.T) {
	priv := secp256k1.New()
	pub := &cryptoapi.PublicKey{Type: secp256k1.KeyType, Key: make([]byte, 20)}

	signer, err := engineWithStore(&privateKeyStore{key: priv}).NewTextSigner(pub, cryptoapi.SchemeBIP137)
	if signer != nil || err == nil {
		t.Fatalf("NewTextSigner = %v, %v; want nil, an error", signer, err)
	}

	if want := "invalid public key length: 20"; err.Error() != want {
		t.Fatalf("NewTextSigner err = %q; want %q", err.Error(), want)
	}
}

func TestEngineNewTextSignerSignsVerifiableText(t *testing.T) {
	priv := secp256k1.New()
	pub := secp256k1.PublicKey(priv)
	engine := engineWithStore(&privateKeyStore{key: priv})

	signer, err := engine.NewTextSigner(pub, cryptoapi.SchemeBIP137)
	if err != nil {
		t.Fatalf("NewTextSigner err = %v; want nil", err)
	}

	sig, err := signer.SignText(astral.NewContext(nil), "hi")
	if err != nil {
		t.Fatalf("SignText err = %v; want nil", err)
	}

	if err := engine.VerifyTextSignature(pub, sig, "hi"); err != nil {
		t.Fatalf("VerifyTextSignature(hi) err = %v; want nil", err)
	}

	if err := engine.VerifyTextSignature(pub, sig, "ho"); !errors.Is(err, cryptomod.ErrInvalidSignature) {
		t.Fatalf("VerifyTextSignature(ho) err = %v; want %v", err, cryptomod.ErrInvalidSignature)
	}
}

func TestEngineNewTextSignerUncompressedKey(t *testing.T) {
	priv := secp256k1.New()
	privKey, pubKey := btcec.PrivKeyFromBytes(priv.Key)
	pub := &cryptoapi.PublicKey{Type: secp256k1.KeyType, Key: pubKey.SerializeUncompressed()}
	engine := engineWithStore(&privateKeyStore{key: priv})

	signer, err := engine.NewTextSigner(pub, cryptoapi.SchemeBIP137)
	if err != nil {
		t.Fatalf("NewTextSigner err = %v; want nil", err)
	}

	ms, ok := signer.(*MessageSigner)
	if !ok {
		t.Fatalf("NewTextSigner returned %T; want *MessageSigner", signer)
	}

	if ms.compressed {
		t.Fatalf("signer.compressed = true; want false for a 65-byte public key")
	}

	if !bytes.Equal(ms.key.Serialize(), privKey.Serialize()) {
		t.Fatalf("signer key = %x; want the key the store returned", ms.key.Serialize())
	}

	sig, err := signer.SignText(astral.NewContext(nil), "hi")
	if err != nil {
		t.Fatalf("SignText err = %v; want nil", err)
	}

	if err := engine.VerifyTextSignature(pub, sig, "hi"); err != nil {
		t.Fatalf("VerifyTextSignature(hi) err = %v; want nil", err)
	}
}

func TestModuleCryptoEngineProvidesTextSigning(t *testing.T) {
	mod := &Module{}

	engine, ok := mod.CryptoEngine().(*Engine)
	if !ok {
		t.Fatalf("CryptoEngine returned %T; want *Engine", mod.CryptoEngine())
	}

	if engine.mod != mod {
		t.Fatalf("engine.mod = %p; want the module %p", engine.mod, mod)
	}

	var iface cryptomod.Engine = engine
	if _, ok := iface.(cryptomod.TextSignerProvider); !ok {
		t.Errorf("engine does not implement cryptomod.TextSignerProvider")
	}

	if _, ok := iface.(cryptomod.TextVerifier); !ok {
		t.Errorf("engine does not implement cryptomod.TextVerifier")
	}

	if _, ok := iface.(cryptomod.HashSignerProvider); ok {
		t.Errorf("engine implements cryptomod.HashSignerProvider; want text-only")
	}
}
