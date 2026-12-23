package secp256k1

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"

	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/decred/dcrd/dcrec/secp256k1/v4"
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

func TestEngineDerivePublicKey(t *testing.T) {
	key := secp256k1api.New()

	got, err := Engine{}.DerivePublicKey(astral.NewContext(nil), key)
	if err != nil {
		t.Fatalf("DerivePublicKey err = %v; want nil", err)
	}

	// why: DerivePublicKey delegates to secp256k1api.PublicKey, so the expected key comes from the curve library.
	wantKey := secp256k1.PrivKeyFromBytes(key.Key).PubKey().SerializeCompressed()
	if got.Type != secp256k1api.KeyType || !bytes.Equal(got.Key, wantKey) {
		t.Fatalf("DerivePublicKey = type %q, key %x; want type %q, key %x", got.Type, got.Key, secp256k1api.KeyType, wantKey)
	}
}

func TestEngineDerivePublicKeyRejectsForeignKeyType(t *testing.T) {
	got, err := Engine{}.DerivePublicKey(astral.NewContext(nil), &cryptoapi.PrivateKey{Type: "ed25519", Key: []byte{1}})
	if got != nil || !errors.Is(err, cryptomod.ErrUnsupportedKeyType) {
		t.Fatalf("DerivePublicKey(ed25519) = %v, %v; want nil, %v", got, err, cryptomod.ErrUnsupportedKeyType)
	}
}

func TestEngineNewHashSignerGuards(t *testing.T) {
	pub := secp256k1api.PublicKey(secp256k1api.New())

	tests := []struct {
		name   string
		key    *cryptoapi.PublicKey
		scheme string
		want   error
	}{
		{"foreign key type", &cryptoapi.PublicKey{Type: "ed25519", Key: pub.Key}, cryptoapi.SchemeASN1, cryptomod.ErrUnsupportedKeyType},
		{"bip137 scheme", pub, cryptoapi.SchemeBIP137, cryptomod.ErrUnsupportedScheme},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			signer, err := Engine{}.NewHashSigner(tt.key, tt.scheme)
			if signer != nil || !errors.Is(err, tt.want) {
				t.Fatalf("NewHashSigner = %v, %v; want nil, %v", signer, err, tt.want)
			}
		})
	}
}

func TestEngineNewHashSignerSignsVerifiableHash(t *testing.T) {
	key := secp256k1api.New()
	pub := secp256k1api.PublicKey(key)
	engine := engineWithStore(&privateKeyStore{key: key})
	hash := sha256.Sum256([]byte("x"))

	signer, err := engine.NewHashSigner(pub, cryptoapi.SchemeASN1)
	if err != nil {
		t.Fatalf("NewHashSigner err = %v; want nil", err)
	}

	sig, err := signer.SignHash(astral.NewContext(nil), hash[:])
	if err != nil {
		t.Fatalf("SignHash err = %v; want nil", err)
	}

	if err := engine.VerifyHashSignature(pub, sig, hash[:]); err != nil {
		t.Fatalf("VerifyHashSignature err = %v; want nil", err)
	}
}

func TestEngineNewHashSignerWrapsKeyLookupError(t *testing.T) {
	lookupErr := errors.New("key not found")
	engine := engineWithStore(&privateKeyStore{err: lookupErr})

	_, err := engine.NewHashSigner(secp256k1api.PublicKey(secp256k1api.New()), cryptoapi.SchemeASN1)
	if !errors.Is(err, lookupErr) {
		t.Fatalf("NewHashSigner err = %v; want it to wrap %v", err, lookupErr)
	}

	if !strings.HasPrefix(err.Error(), "failed to get private key") {
		t.Fatalf("NewHashSigner err = %q; want prefix %q", err, "failed to get private key")
	}
}

func TestEngineVerifyHashSignatureRejects(t *testing.T) {
	key := secp256k1api.New()
	pub := secp256k1api.PublicKey(key)
	hash := sha256.Sum256([]byte("x"))
	other := sha256.Sum256([]byte("y"))

	signer, err := engineWithStore(&privateKeyStore{key: key}).NewHashSigner(pub, cryptoapi.SchemeASN1)
	if err != nil {
		t.Fatalf("NewHashSigner err = %v; want nil", err)
	}
	sig, err := signer.SignHash(astral.NewContext(nil), hash[:])
	if err != nil {
		t.Fatalf("SignHash err = %v; want nil", err)
	}

	tests := []struct {
		name  string
		key   *cryptoapi.PublicKey
		sig   *cryptoapi.Signature
		hash  []byte
		want  error
		cause bool
	}{
		{"matching hash", pub, sig, hash[:], nil, false},
		{"foreign key type", &cryptoapi.PublicKey{Type: "ed25519", Key: pub.Key}, sig, hash[:], cryptomod.ErrUnsupportedKeyType, false},
		{"bip137 scheme", pub, &cryptoapi.Signature{Scheme: cryptoapi.SchemeBIP137, Data: sig.Data}, hash[:], cryptomod.ErrUnsupportedScheme, false},
		{"unparsable key", &cryptoapi.PublicKey{Type: secp256k1api.KeyType, Key: []byte{1, 2, 3}}, sig, hash[:], cryptomod.ErrInvalidSignature, true},
		{"different hash", pub, sig, other[:], cryptomod.ErrInvalidSignature, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := (Engine{}).VerifyHashSignature(tt.key, tt.sig, tt.hash)
			if !errors.Is(err, tt.want) {
				t.Fatalf("VerifyHashSignature err = %v; want %v", err, tt.want)
			}
			// note: cause marks the parse failure, which wraps the parser's error and so differs from the bare sentinel.
			if tt.cause && err == tt.want {
				t.Fatalf("VerifyHashSignature err = %v; want it to wrap a cause besides %v", err, tt.want)
			}
		})
	}
}

func TestModuleCryptoEngine(t *testing.T) {
	mod := &Module{}

	engine := mod.CryptoEngine()

	got, ok := engine.(*Engine)
	if !ok {
		t.Fatalf("CryptoEngine() = %T; want *Engine", engine)
	}
	if got.mod != mod {
		t.Fatalf("CryptoEngine().mod = %p; want the module %p", got.mod, mod)
	}

	// why: the crypto module discovers capabilities by type assertion, so the set of interfaces is the engine's contract.
	if _, ok := engine.(cryptomod.PublicKeyDeriver); !ok {
		t.Error("CryptoEngine() does not implement PublicKeyDeriver")
	}
	if _, ok := engine.(cryptomod.HashSignerProvider); !ok {
		t.Error("CryptoEngine() does not implement HashSignerProvider")
	}
	if _, ok := engine.(cryptomod.HashVerifier); !ok {
		t.Error("CryptoEngine() does not implement HashVerifier")
	}
	if _, ok := engine.(cryptomod.TextSignerProvider); ok {
		t.Error("CryptoEngine() implements TextSignerProvider; want only hash signing")
	}
}
