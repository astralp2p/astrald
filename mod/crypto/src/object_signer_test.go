package crypto

import (
	"encoding/base64"
	"errors"
	"testing"

	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
)

// recordingSignerEngine provides a hash and a text signer for any key and
// records what it is asked to sign.
//
// why: localEngine ignores the hash and the text it signs, so it cannot show
// what an object signer hands to the engine.
type recordingSignerEngine struct {
	sig     *cryptoapi.Signature
	signErr error

	keys    []*cryptoapi.PublicKey
	schemes []string
	hashes  [][]byte
	texts   []string
}

func (e *recordingSignerEngine) NewHashSigner(key *cryptoapi.PublicKey, scheme string) (cryptomod.HashSigner, error) {
	e.keys = append(e.keys, key)
	e.schemes = append(e.schemes, scheme)
	return e, nil
}

func (e *recordingSignerEngine) NewTextSigner(key *cryptoapi.PublicKey, scheme string) (cryptomod.TextSigner, error) {
	e.keys = append(e.keys, key)
	e.schemes = append(e.schemes, scheme)
	return e, nil
}

func (e *recordingSignerEngine) SignHash(_ *astral.Context, hash []byte) (*cryptoapi.Signature, error) {
	e.hashes = append(e.hashes, hash)
	return e.sig, e.signErr
}

func (e *recordingSignerEngine) SignText(_ *astral.Context, text string) (*cryptoapi.Signature, error) {
	e.texts = append(e.texts, text)
	return e.sig, e.signErr
}

func TestSignObjectWithoutAnEngineIsUnsupported(t *testing.T) {
	mod := &Module{}
	signer, _ := mod.ObjectSigner(secp256k1.PublicKey(secp256k1.New()))

	sig, err := signer.SignObject(astral.NewContext(nil), newSignableTextObject())

	if !errors.Is(err, cryptomod.ErrUnsupported) {
		t.Fatalf("SignObject err = %v; want %v", err, cryptomod.ErrUnsupported)
	}
	if sig != nil {
		t.Errorf("SignObject = %v; want nil", sig)
	}
}

func TestSignObjectSignsTheObjectsHash(t *testing.T) {
	want := &cryptoapi.Signature{Scheme: cryptoapi.SchemeASN1, Data: []byte("engine-sig")}
	engine := &recordingSignerEngine{sig: want}
	mod := &Module{}
	mod.AddEngine(engine)
	key := secp256k1.PublicKey(secp256k1.New())
	obj := newSignableTextObject()
	signer, _ := mod.ObjectSigner(key)

	got, err := signer.SignObject(astral.NewContext(nil), obj)

	if err != nil {
		t.Fatalf("SignObject err = %v; want nil", err)
	}
	if got != want {
		t.Errorf("SignObject = %v; want the engine's signature %v", got, want)
	}
	if len(engine.hashes) != 1 || string(engine.hashes[0]) != string(obj.SignableHash()) {
		t.Errorf("engine signed %x; want %x", engine.hashes, obj.SignableHash())
	}
	if len(engine.keys) != 1 || engine.keys[0] != key || engine.schemes[0] != cryptoapi.SchemeASN1 {
		t.Errorf("engine asked for %v under %v; want %v under %q", engine.keys, engine.schemes, key, cryptoapi.SchemeASN1)
	}
}

func TestSignObjectReturnsTheEngineError(t *testing.T) {
	signErr := errors.New("device refused")
	mod := &Module{}
	mod.AddEngine(&recordingSignerEngine{signErr: signErr})
	signer, _ := mod.ObjectSigner(secp256k1.PublicKey(secp256k1.New()))

	sig, err := signer.SignObject(astral.NewContext(nil), newSignableTextObject())

	if !errors.Is(err, signErr) {
		t.Fatalf("SignObject err = %v; want %v", err, signErr)
	}
	if sig != nil {
		t.Errorf("SignObject = %v; want nil", sig)
	}
}

func TestSignTextObjectWithoutAnEngineIsUnsupported(t *testing.T) {
	mod := &Module{}
	signer, _ := mod.TextObjectSigner(secp256k1.PublicKey(secp256k1.New()))

	sig, err := signer.SignTextObject(astral.NewContext(nil), newSignableTextObject())

	if !errors.Is(err, cryptomod.ErrUnsupported) {
		t.Fatalf("SignTextObject err = %v; want %v", err, cryptomod.ErrUnsupported)
	}
	if sig != nil {
		t.Errorf("SignTextObject = %v; want nil", sig)
	}
}

func TestSignTextObjectSignsTheCommittedText(t *testing.T) {
	want := &cryptoapi.Signature{Scheme: cryptoapi.SchemeBIP137, Data: []byte("engine-sig")}
	engine := &recordingSignerEngine{sig: want}
	mod := &Module{}
	mod.AddEngine(engine)
	key := secp256k1.PublicKey(secp256k1.New())
	obj := newSignableTextObject()
	signer, _ := mod.TextObjectSigner(key)

	got, err := signer.SignTextObject(astral.NewContext(nil), obj)

	if err != nil {
		t.Fatalf("SignTextObject err = %v; want nil", err)
	}
	if got != want {
		t.Errorf("SignTextObject = %v; want the engine's signature %v", got, want)
	}

	wantText := "[" + base64.StdEncoding.EncodeToString(obj.SignableHash()[:15]) + "] " + obj.SignableText()
	if len(engine.texts) != 1 || engine.texts[0] != wantText {
		t.Errorf("engine signed %q; want [%q]", engine.texts, wantText)
	}
	if len(engine.keys) != 1 || engine.keys[0] != key || engine.schemes[0] != cryptoapi.SchemeBIP137 {
		t.Errorf("engine asked for %v under %v; want %v under %q", engine.keys, engine.schemes, key, cryptoapi.SchemeBIP137)
	}
}

func TestSignTextObjectReturnsTheEngineError(t *testing.T) {
	signErr := errors.New("device refused")
	mod := &Module{}
	mod.AddEngine(&recordingSignerEngine{signErr: signErr})
	signer, _ := mod.TextObjectSigner(secp256k1.PublicKey(secp256k1.New()))

	sig, err := signer.SignTextObject(astral.NewContext(nil), newSignableTextObject())

	if !errors.Is(err, signErr) {
		t.Fatalf("SignTextObject err = %v; want %v", err, signErr)
	}
	if sig != nil {
		t.Errorf("SignTextObject = %v; want nil", sig)
	}
}
