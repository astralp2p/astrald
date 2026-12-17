package crypto

import (
	"encoding/base64"
	"errors"
	"fmt"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"

	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/dir"
	"github.com/astralp2p/astrald/mod/objects"
)

type Deps struct {
	Auth    auth.Module
	Dir     dir.Module
	Objects objects.Module
}

type Module struct {
	Deps
	config  Config
	node    astral.Node
	log     *log.Logger
	nodeKey *cryptoapi.PrivateKey
	assets  assets.Assets
	db      *DB
	router  routing.OpRouter
	ctx     *astral.Context

	engines sig.Set[cryptomod.Engine]
	signers signerRegistry
}

var _ cryptomod.Module = &Module{}

func (mod *Module) Run(ctx *astral.Context) error {
	mod.ctx = ctx

	for _, repoName := range mod.config.Repos {
		repo := mod.Objects.GetRepository(repoName)
		if repo == nil {
			mod.log.Logv(1, "cannot index %v: repository not found", repoName)
			continue
		}

		go func() {
			err := mod.indexRepo(ctx, repo)
			if err != nil {
				mod.log.Logv(1, "indexing %v disabled: %v", repo.Label(), err)
			}
		}()
	}

	<-ctx.Done()
	return nil
}

func (mod *Module) PrivateKeyID(key *cryptoapi.PublicKey) (*astral.ObjectID, error) {
	keyText, err := key.MarshalText()
	if err != nil {
		return nil, err
	}

	row, err := mod.db.findPrivateKeyByPublicKey(string(keyText))
	if err != nil {
		return nil, err
	}

	return row.KeyID, nil
}

func (mod *Module) PrivateKey(ctx *astral.Context, key *cryptoapi.PublicKey) (*cryptoapi.PrivateKey, error) {
	keyText, err := key.MarshalText()
	if err != nil {
		return nil, err
	}

	row, err := mod.db.findPrivateKeyByPublicKey(string(keyText))
	if err != nil {
		return nil, err
	}

	object, err := mod.Objects.Load(ctx, mod.Objects.ReadDefault(), row.KeyID)
	switch object := object.(type) {
	case nil:
		return nil, err

	case *cryptoapi.PrivateKey:
		return object, nil

	default:
		return nil, astral.NewErrUnexpectedObject(object)
	}
}

func (mod *Module) DerivePublicKey(ctx *astral.Context, key *cryptoapi.PrivateKey) (*cryptoapi.PublicKey, error) {
	return dispatchResult[cryptomod.PublicKeyDeriver, *cryptoapi.PublicKey](
		mod.engines.Clone(),
		func(d cryptomod.PublicKeyDeriver) (*cryptoapi.PublicKey, error) {
			return d.DerivePublicKey(ctx, key)
		},
	)
}

// NewHashSigner returns a signer for the local private key of key, or else
// through the binding that claims key for scheme.
//
// why local first: otherwise an app could claim the User's key and read everything
// signed under it. Engine order is a map's iteration order, so the binding is an
// explicit second step and not one more engine.
func (mod *Module) NewHashSigner(key *cryptoapi.PublicKey, scheme string) (cryptomod.HashSigner, error) {
	signer, err := dispatchResult[cryptomod.HashSignerProvider, cryptomod.HashSigner](
		mod.engines.Clone(),
		func(p cryptomod.HashSignerProvider) (cryptomod.HashSigner, error) {
			return p.NewHashSigner(key, scheme)
		},
	)
	if err == nil {
		return signer, nil
	}

	// note: a pair names the request its scheme is signed through, so a text
	// scheme never reaches a hash signer.
	if scheme != cryptoapi.SchemeASN1 {
		return nil, err
	}

	binding := mod.signers.find(key, scheme)
	if binding == nil {
		return nil, err
	}

	return &bindingHashSigner{binding: binding, key: key, scheme: scheme}, nil
}

// NodeSigner returns a signer for the node's own secp256k1 key.
// Panics if no engine can provide one.
func (mod *Module) NodeSigner() cryptomod.HashSigner {
	signer, err := mod.NewHashSigner(&cryptoapi.PublicKey{
		Type: "secp256k1",
		Key:  mod.node.Identity().PublicKey().SerializeCompressed(),
	}, cryptoapi.SchemeASN1)
	if err != nil {
		panic(err)
	}

	return signer
}

func (mod *Module) VerifyHashSignature(key *cryptoapi.PublicKey, sig *cryptoapi.Signature, hash []byte) error {
	switch {
	case key == nil:
		return errors.New("public key is nil")
	case len(key.Key) == 0:
		return errors.New("public key data is empty")
	case len(key.Type) == 0:
		return errors.New("public key type is empty")
	case sig == nil:
		return errors.New("signature is nil")
	case len(sig.Data) == 0:
		return errors.New("signature data is empty")
	case len(sig.Scheme) == 0:
		return errors.New("signature scheme is empty")
	case len(hash) == 0:
		return errors.New("hash is empty")
	}

	return dispatchVerify[cryptomod.HashVerifier](
		mod.engines.Clone(),
		func(v cryptomod.HashVerifier) error {
			return v.VerifyHashSignature(key, sig, hash)
		},
	)
}

// NewTextSigner returns a signer for the local private key of key, or else
// through the binding that claims key for scheme. See NewHashSigner for why local
// comes first.
func (mod *Module) NewTextSigner(key *cryptoapi.PublicKey, scheme string) (cryptomod.TextSigner, error) {
	signer, err := dispatchResult[cryptomod.TextSignerProvider, cryptomod.TextSigner](
		mod.engines.Clone(),
		func(p cryptomod.TextSignerProvider) (cryptomod.TextSigner, error) {
			return p.NewTextSigner(key, scheme)
		},
	)
	if err == nil {
		return signer, nil
	}

	// note: a pair names the request its scheme is signed through, so a hash
	// scheme never reaches a text signer.
	if scheme != cryptoapi.SchemeBIP137 {
		return nil, err
	}

	binding := mod.signers.find(key, scheme)
	if binding == nil {
		return nil, err
	}

	return &bindingTextSigner{binding: binding, key: key, scheme: scheme}, nil
}

func (mod *Module) VerifyTextSignature(key *cryptoapi.PublicKey, sig *cryptoapi.Signature, msg string) error {
	switch {
	case key == nil:
		return errors.New("public key is nil")
	case len(key.Key) == 0:
		return errors.New("public key data is empty")
	case len(key.Type) == 0:
		return errors.New("public key type is empty")
	case sig == nil:
		return errors.New("signature is nil")
	case len(sig.Data) == 0:
		return errors.New("signature data is empty")
	case len(sig.Scheme) == 0:
		return errors.New("signature scheme is empty")
	case len(msg) == 0:
		return errors.New("message is empty")
	}

	return dispatchVerify[cryptomod.TextVerifier](
		mod.engines.Clone(),
		func(v cryptomod.TextVerifier) error {
			return v.VerifyTextSignature(key, sig, msg)
		},
	)
}

func (mod *Module) ObjectSigner(key *cryptoapi.PublicKey) (cryptomod.ObjectSigner, error) {
	return &ObjectSigner{
		mod:    mod,
		scheme: cryptoapi.SchemeASN1,
		key:    key,
	}, nil
}

func (mod *Module) VerifyObjectSignature(key *cryptoapi.PublicKey, signature *cryptoapi.Signature, object cryptoapi.SignableObject) error {
	return mod.VerifyHashSignature(key, signature, object.SignableHash())
}

func (mod *Module) TextObjectSigner(key *cryptoapi.PublicKey) (cryptomod.TextObjectSigner, error) {
	return &TextObjectSigner{
		mod:    mod,
		scheme: cryptoapi.SchemeBIP137,
		key:    key,
	}, nil
}

func (mod *Module) VerifyTextObjectSignature(key *cryptoapi.PublicKey, signature *cryptoapi.Signature, object cryptoapi.SignableTextObject) error {
	return mod.VerifyTextSignature(key, signature, mod.formatSignableText(object))
}

func (mod *Module) formatSignableText(object cryptoapi.SignableTextObject) string {
	commitment := base64.StdEncoding.EncodeToString(object.SignableHash()[0:15])

	return fmt.Sprintf("[%s] %s", commitment, object.SignableText())
}

// Sign signs obj as key, preferring an object (hash) signature and falling back
// to a text signature when no hash signer exists for the key.
// A key nothing signs as answers *cryptomod.ErrKeyNotHeld.
//
// why a signing failure is returned as is: the scheme is chosen by which signer
// exists, not by which one succeeds. A signer may have asked a person, so a second
// attempt under another scheme is a second prompt on a device.
func (mod *Module) Sign(ctx *astral.Context, key *cryptoapi.PublicKey, obj cryptoapi.SignableTextObject) (*cryptoapi.Signature, error) {
	if signer, err := mod.NewHashSigner(key, cryptoapi.SchemeASN1); err == nil {
		return signer.SignHash(ctx, obj.SignableHash())
	}

	// note: dispatch answers ErrUnsupported whenever no engine yields a signer.
	signer, err := mod.NewTextSigner(key, cryptoapi.SchemeBIP137)
	if err != nil {
		return nil, &cryptomod.ErrKeyNotHeld{Key: key}
	}

	return signer.SignText(ctx, mod.formatSignableText(obj))
}

// Verify checks sig against obj using key, dispatching on the signature scheme.
func (mod *Module) Verify(key *cryptoapi.PublicKey, sig *cryptoapi.Signature, obj cryptoapi.SignableTextObject) error {
	if sig == nil {
		return errors.New("signature is nil")
	}

	switch sig.Scheme {
	case cryptoapi.SchemeASN1:
		return mod.VerifyObjectSignature(key, sig, obj)
	case cryptoapi.SchemeBIP137:
		return mod.VerifyTextObjectSignature(key, sig, obj)
	default:
		return fmt.Errorf("unsupported signature scheme: %s", sig.Scheme)
	}
}

// indexRepo scans and follows the given repo and attempts to index all private keys it encounters
func (mod *Module) indexRepo(ctx *astral.Context, repo objects.Repository) error {
	// why: the follower reads every small object in the repository. Housekeeping reads leave last-touched times unchanged (VFS 6, §11 "objects: last touched").
	ctx = objects.WithHousekeeping(ctx)

	scan, err := repo.Scan(ctx, true)
	if err != nil {
		return err
	}

	mod.log.Logv(1, "auto-indexing %v", repo.Label())

	for objectID := range scan {
		if objectID == nil {
			continue
		}

		if objectID.Size > maxObjectSize {
			// skip large objects
			continue
		}

		object, err := mod.Objects.Load(ctx, repo, objectID)
		switch object := object.(type) {
		case nil:
			switch {
			case errors.Is(err, astral.ErrBlueprintNotFound):
				// ignore missing blueprints
			default:
				// log other errors
				mod.log.Logv(2, "indexRepo: error loading object %v from %v: %v", objectID, repo, err)
			}

		case *cryptoapi.PrivateKey:
			// attempt to index private keys
			err = mod.indexPrivateKey(object)
			if err == nil {
				mod.log.Logv(2, "indexed private key %v (%v)", objectID, object.Type)
			}
		}
	}

	return nil
}

// indexPrivateKey attempts to index the given private key
func (mod *Module) indexPrivateKey(key *cryptoapi.PrivateKey) error {
	keyID, err := astral.ResolveObjectID(key)
	if err != nil {
		return err
	}

	pubKey, err := mod.DerivePublicKey(mod.ctx, key)
	if err != nil {
		return err
	}

	pubKeyID, err := astral.ResolveObjectID(pubKey)
	if err != nil {
		return err
	}

	pubKeyText, err := pubKey.MarshalText()
	if err != nil {
		return err
	}

	_, err = mod.db.createPrivateKey(keyID, string(key.Type), pubKeyID, string(pubKeyText))

	return err
}

func (mod *Module) AddToIndex(object astral.Object) error {
	switch object := object.(type) {
	case *cryptoapi.PrivateKey:
		return mod.indexPrivateKey(object)
	}

	return astral.NewErrUnexpectedObject(object)
}

func (mod *Module) AddEngine(engine cryptomod.Engine) {
	mod.engines.Add(engine)
}

func (mod *Module) Router() astral.Router {
	return &mod.router
}

func (mod *Module) String() string {
	return cryptomod.ModuleName
}
