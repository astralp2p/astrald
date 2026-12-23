package crypto

import (
	"errors"
	"testing"

	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/mod/objects"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	secp256k1src "github.com/astralp2p/astrald/mod/secp256k1/src"
	"gorm.io/gorm"
)

// scriptedLoad is the answer a scriptedObjects gives for one object ID.
type scriptedLoad struct {
	object astral.Object
	err    error
}

// loadCall records one Load on a scriptedObjects.
type loadCall struct {
	repo objects.Repository
	id   *astral.ObjectID
}

// scriptedObjects is an objects.Module that answers ReadDefault and Load from a
// script and records every call.
//
// why: the embedded nil interface satisfies objects.Module without implementing
// it. Any method other than ReadDefault and Load panics, which is the assertion
// that the code under test reads nothing else.
type scriptedObjects struct {
	objects.Module
	defaultRepo  objects.Repository
	results      map[string]scriptedLoad
	loads        []loadCall
	readDefaults int
}

func (o *scriptedObjects) ReadDefault() objects.Repository {
	o.readDefaults++
	return o.defaultRepo
}

func (o *scriptedObjects) Load(_ *astral.Context, repo objects.Repository, id *astral.ObjectID) (astral.Object, error) {
	o.loads = append(o.loads, loadCall{repo: repo, id: id})

	res, ok := o.results[id.String()]
	if !ok {
		return nil, errors.New("unscripted load")
	}
	return res.object, res.err
}

// scriptedRepo is an objects.Repository whose Scan yields a fixed ID list or
// fails.
type scriptedRepo struct {
	objects.Repository
	ids     []*astral.ObjectID
	scanErr error
}

func (r *scriptedRepo) Label() string { return "scripted" }

func (r *scriptedRepo) Scan(*astral.Context, bool) (<-chan *astral.ObjectID, error) {
	if r.scanErr != nil {
		return nil, r.scanErr
	}

	out := make(chan *astral.ObjectID, len(r.ids))
	for _, id := range r.ids {
		out <- id
	}
	close(out)
	return out, nil
}

// newObjectsModule returns a key-index module wired to the scripted objects.
func newObjectsModule(t *testing.T, o objects.Module) *Module {
	t.Helper()

	mod := newKeyIndexModule(t)
	mod.Objects = o
	mod.ctx = astral.NewContext(nil)
	return mod
}

func TestPrivateKeyUnindexedKeyIsNotFound(t *testing.T) {
	o := &scriptedObjects{}
	mod := newObjectsModule(t, o)

	key, err := mod.PrivateKey(astral.NewContext(nil), secp256k1.PublicKey(secp256k1.New()))

	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("PrivateKey err = %v; want %v", err, gorm.ErrRecordNotFound)
	}
	if key != nil {
		t.Errorf("PrivateKey = %v; want nil", key)
	}
	if len(o.loads) != 0 || o.readDefaults != 0 {
		t.Errorf("objects module used: %d loads, %d ReadDefault; want none", len(o.loads), o.readDefaults)
	}
}

func TestPrivateKeyLoadsTheIndexedKeyFromTheDefaultRepo(t *testing.T) {
	stored := secp256k1.New()
	repo := &scriptedRepo{}
	o := &scriptedObjects{
		defaultRepo: repo,
		results:     map[string]scriptedLoad{},
	}
	o.results[mustObjectID(t, stored).String()] = scriptedLoad{object: stored}
	mod := newObjectsModule(t, o)

	if err := mod.indexPrivateKey(stored); err != nil {
		t.Fatalf("indexPrivateKey: %v", err)
	}

	got, err := mod.PrivateKey(astral.NewContext(nil), secp256k1.PublicKey(stored))
	if err != nil {
		t.Fatalf("PrivateKey err = %v; want nil", err)
	}
	if got != stored {
		t.Errorf("PrivateKey = %v; want the stored key %v", got, stored)
	}

	if len(o.loads) != 1 {
		t.Fatalf("%d loads; want 1", len(o.loads))
	}
	if o.loads[0].repo != objects.Repository(repo) {
		t.Errorf("Load repo = %v; want the default repo", o.loads[0].repo)
	}
	if want := mustObjectID(t, stored); !o.loads[0].id.IsEqual(want) {
		t.Errorf("Load id = %v; want the key's id %v", o.loads[0].id, want)
	}
}

func TestPrivateKeyRejectsAnObjectThatIsNotAPrivateKey(t *testing.T) {
	stored := secp256k1.New()
	o := &scriptedObjects{results: map[string]scriptedLoad{
		mustObjectID(t, stored).String(): {object: secp256k1.PublicKey(stored)},
	}}
	mod := newObjectsModule(t, o)

	if err := mod.indexPrivateKey(stored); err != nil {
		t.Fatalf("indexPrivateKey: %v", err)
	}

	key, err := mod.PrivateKey(astral.NewContext(nil), secp256k1.PublicKey(stored))

	var unexpected *astral.ErrUnexpectedObject
	if !errors.As(err, &unexpected) {
		t.Fatalf("PrivateKey err = %v; want *astral.ErrUnexpectedObject", err)
	}
	if key != nil {
		t.Errorf("PrivateKey = %v; want nil", key)
	}
}

func TestPrivateKeyReturnsTheLoadError(t *testing.T) {
	stored := secp256k1.New()
	loadErr := errors.New("repository unreadable")
	o := &scriptedObjects{results: map[string]scriptedLoad{
		mustObjectID(t, stored).String(): {err: loadErr},
	}}
	mod := newObjectsModule(t, o)

	if err := mod.indexPrivateKey(stored); err != nil {
		t.Fatalf("indexPrivateKey: %v", err)
	}

	key, err := mod.PrivateKey(astral.NewContext(nil), secp256k1.PublicKey(stored))

	if !errors.Is(err, loadErr) {
		t.Fatalf("PrivateKey err = %v; want %v", err, loadErr)
	}
	if key != nil {
		t.Errorf("PrivateKey = %v; want nil", key)
	}
}

func TestNodeSignerPanicsWithoutAnEngine(t *testing.T) {
	mod := &Module{node: &identityNode{id: astral.GenerateIdentity()}}

	defer func() {
		got, _ := recover().(error)
		if !errors.Is(got, cryptomod.ErrUnsupported) {
			t.Fatalf("NodeSigner panic = %v; want %v", got, cryptomod.ErrUnsupported)
		}
	}()

	mod.NodeSigner()
	t.Fatal("NodeSigner returned; want panic")
}

func TestNodeSignerSignsWithTheNodeKey(t *testing.T) {
	node := astral.GenerateIdentity()
	engine := &localEngine{key: secp256k1.FromIdentity(node)}
	mod := &Module{node: &identityNode{id: node}}
	mod.AddEngine(engine)

	signer := mod.NodeSigner()

	if signer != cryptomod.HashSigner(engine) {
		t.Fatalf("NodeSigner = %v; want the engine keyed to the node identity", signer)
	}
}

func TestVerifyObjectSignature(t *testing.T) {
	key := secp256k1.New()
	obj := newSignableTextObject()
	mod := &Module{}
	mod.AddEngine(secp256k1src.Engine{})

	sig, err := secp256k1mod.NewHashSignerASN1(key).SignHash(astral.NewContext(nil), obj.SignableHash())
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	pub := secp256k1.PublicKey(key)

	if err := mod.VerifyObjectSignature(pub, sig, obj); err != nil {
		t.Fatalf("VerifyObjectSignature(valid) err = %v; want nil", err)
	}

	sig.Data[len(sig.Data)-1] ^= 0xff
	if err := mod.VerifyObjectSignature(pub, sig, obj); !errors.Is(err, cryptomod.ErrInvalidSignature) {
		t.Fatalf("VerifyObjectSignature(flipped) err = %v; want %v", err, cryptomod.ErrInvalidSignature)
	}
}

func TestAddToIndexIndexesAPrivateKey(t *testing.T) {
	mod := newKeyIndexModule(t)
	key := secp256k1.New()

	if err := mod.AddToIndex(key); err != nil {
		t.Fatalf("AddToIndex err = %v; want nil", err)
	}

	got, err := mod.PrivateKeyID(secp256k1.PublicKey(key))
	if err != nil {
		t.Fatalf("PrivateKeyID err = %v; want nil", err)
	}
	if want := mustObjectID(t, key); !got.IsEqual(want) {
		t.Fatalf("PrivateKeyID = %v; want %v", got, want)
	}
}

func TestIndexRepoIndexesOnlyPrivateKeys(t *testing.T) {
	key := secp256k1.New()
	keyID := mustObjectID(t, key)
	textID := mustObjectID(t, astral.NewString8("text"))
	unknownID := &astral.ObjectID{Size: 30, Hash: [32]byte{3}}
	unreadableID := &astral.ObjectID{Size: 31, Hash: [32]byte{4}}
	oversizeID := &astral.ObjectID{Size: maxObjectSize + 1, Hash: [32]byte{5}}

	o := &scriptedObjects{results: map[string]scriptedLoad{
		keyID.String():        {object: key},
		textID.String():       {object: astral.NewString8("text")},
		unknownID.String():    {err: astral.ErrBlueprintNotFound},
		unreadableID.String(): {err: errors.New("unreadable")},
	}}
	mod := newObjectsModule(t, o)
	repo := &scriptedRepo{ids: []*astral.ObjectID{nil, oversizeID, unknownID, unreadableID, textID, keyID}}

	if err := mod.indexRepo(astral.NewContext(nil), repo); err != nil {
		t.Fatalf("indexRepo err = %v; want nil", err)
	}

	for _, call := range o.loads {
		if call.id.IsEqual(oversizeID) {
			t.Error("Load called for the oversize object; want it skipped")
		}
		if call.repo != objects.Repository(repo) {
			t.Errorf("Load repo = %v; want the scanned repo", call.repo)
		}
	}
	if len(o.loads) != 4 {
		t.Errorf("%d loads; want 4 (unknown, unreadable, text, key)", len(o.loads))
	}

	if got, err := mod.PrivateKeyID(secp256k1.PublicKey(key)); err != nil || !got.IsEqual(keyID) {
		t.Errorf("PrivateKeyID = %v, %v; want %v, nil", got, err, keyID)
	}

	var rows int64
	if err := mod.db.Model(&dbPrivateKey{}).Count(&rows).Error; err != nil || rows != 1 {
		t.Errorf("indexed rows = %d, %v; want 1, nil", rows, err)
	}
}

func TestIndexRepoReturnsTheScanError(t *testing.T) {
	scanErr := errors.New("scan refused")
	mod := &Module{Deps: Deps{Objects: &scriptedObjects{}}, log: log.New(nil)}

	err := mod.indexRepo(astral.NewContext(nil), &scriptedRepo{scanErr: scanErr})

	if !errors.Is(err, scanErr) {
		t.Fatalf("indexRepo err = %v; want %v", err, scanErr)
	}
}

func TestObjectSignersCarryTheirSchemeAndKey(t *testing.T) {
	mod := &Module{}
	key := secp256k1.PublicKey(secp256k1.New())

	hashSigner, err := mod.ObjectSigner(key)
	if err != nil {
		t.Fatalf("ObjectSigner err = %v; want nil", err)
	}
	hs, ok := hashSigner.(*ObjectSigner)
	if !ok {
		t.Fatalf("ObjectSigner = %T; want *ObjectSigner", hashSigner)
	}
	if hs.mod != mod || hs.scheme != cryptoapi.SchemeASN1 || hs.key != key {
		t.Errorf("ObjectSigner = {%p %q %p}; want {%p %q %p}", hs.mod, hs.scheme, hs.key, mod, cryptoapi.SchemeASN1, key)
	}

	textSigner, err := mod.TextObjectSigner(key)
	if err != nil {
		t.Fatalf("TextObjectSigner err = %v; want nil", err)
	}
	ts, ok := textSigner.(*TextObjectSigner)
	if !ok {
		t.Fatalf("TextObjectSigner = %T; want *TextObjectSigner", textSigner)
	}
	if ts.mod != mod || ts.scheme != cryptoapi.SchemeBIP137 || ts.key != key {
		t.Errorf("TextObjectSigner = {%p %q %p}; want {%p %q %p}", ts.mod, ts.scheme, ts.key, mod, cryptoapi.SchemeBIP137, key)
	}
}
