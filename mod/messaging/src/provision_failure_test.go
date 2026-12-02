package messaging

import (
	"errors"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// note: provisionFailureObjects is a stubObjects whose Store answers err: for every
// object, or only for a signed contract when contractsOnly is set.
type provisionFailureObjects struct {
	*stubObjects
	err           error
	contractsOnly bool
}

func (o *provisionFailureObjects) Store(ctx *astral.Context, repo objectsmod.Repository, obj astral.Object) (*astral.ObjectID, error) {
	_, contract := obj.(*auth.SignedContract)
	if o.err != nil && (contract || !o.contractsOnly) {
		return nil, o.err
	}
	return o.stubObjects.Store(ctx, repo, obj)
}

// note: provisionFailureKeys is a keyring whose AddToIndex answers err.
type provisionFailureKeys struct {
	*keyring
	err error
}

func (k *provisionFailureKeys) AddToIndex(astral.Object) error { return k.err }

// note: provisionFailureAuth is the test module's auth with injectable failures:
// SignSubject answers signErr, and IndexContract answers indexErr for a
// contract carrying a host_mailbox_action permit.
type provisionFailureAuth struct {
	authmod.Module
	signErr  error
	indexErr error
}

func (a *provisionFailureAuth) SignSubject(ctx *astral.Context, sc *auth.SignedContract) (*crypto.Signature, error) {
	if a.signErr != nil {
		return nil, a.signErr
	}
	return a.Module.SignSubject(ctx, sc)
}

func (a *provisionFailureAuth) IndexContract(ctx *astral.Context, sc *auth.SignedContract) error {
	hosting := len(sc.HasPermit(messaging.HostMailboxAction{}.ObjectType())) != 0
	if a.indexErr != nil && hosting {
		return a.indexErr
	}
	return a.Module.IndexContract(ctx, sc)
}

// note: provisionFailureNoMailbox fails the test when the module indexes or mirrors
// any mailbox.
func provisionFailureNoMailbox(t *testing.T, mod *Module) {
	t.Helper()

	rows, err := mod.db.ListMailboxes()
	if err != nil || len(rows) != 0 {
		t.Fatalf("index rows after a failed create: %v, err %v; want none", len(rows), err)
	}
	if n := mod.mailboxes.Len(); n != 0 {
		t.Fatalf("%v mailboxes mirrored after a failed create, want none", n)
	}
}

// note: a hosting contract is issued by the identity with its own key, so an
// identity whose key the node does not hold gets no contract and no entry.
func TestSignHostingFailsForAnIdentityTheNodeHoldsNoKeyFor(t *testing.T) {
	mod, _, _ := testIdentityModule(t)
	identity := astral.GenerateIdentity()

	entry, err := mod.signHosting(mod.ctx, identity)
	if err == nil || !strings.Contains(err.Error(), "the node holds no private key for this identity") {
		t.Fatalf("sign hosting answered %v, want the keyring's missing key error", err)
	}
	if entry != (mailbox{}) {
		t.Fatalf("sign hosting answered entry %+v, want none", entry)
	}
	if list := hostingContracts(t, mod, identity); len(list) != 0 {
		t.Fatalf("%v hosting contracts indexed for the identity, want none", len(list))
	}
}

func TestSignHostingFailsWhenTheContractIsNotStored(t *testing.T) {
	mod, _, _ := testIdentityModule(t)
	identity := keysOf(mod).mint()
	storeDown := errors.New("store down")
	mod.Objects = &provisionFailureObjects{stubObjects: &stubObjects{}, err: storeDown}

	entry, err := mod.signHosting(mod.ctx, identity)
	if !errors.Is(err, storeDown) {
		t.Fatalf("sign hosting answered %v, want %v", err, storeDown)
	}
	if entry != (mailbox{}) {
		t.Fatalf("sign hosting answered entry %+v, want none", entry)
	}
}

// note: a hosting contract auth refuses to index is never stored.
func TestSignHostingFailsWhenTheContractIsNotIndexed(t *testing.T) {
	mod, _, _ := testIdentityModule(t)
	identity := keysOf(mod).mint()
	indexDown := errors.New("index down")
	mod.Auth = &provisionFailureAuth{Module: mod.Auth, indexErr: indexDown}

	entry, err := mod.signHosting(mod.ctx, identity)
	if !errors.Is(err, indexDown) {
		t.Fatalf("sign hosting answered %v, want %v", err, indexDown)
	}
	if entry != (mailbox{}) {
		t.Fatalf("sign hosting answered entry %+v, want none", entry)
	}
	if n := len(mod.Objects.(*stubObjects).stored); n != 0 {
		t.Fatalf("%v objects stored after a refused index, want none", n)
	}
}

func TestMintIdentityFailsWhenNothingCanBeStored(t *testing.T) {
	mod, _, _ := testIdentityModule(t)
	storeDown := errors.New("store down")
	mod.Objects = &provisionFailureObjects{stubObjects: &stubObjects{}, err: storeDown}

	if _, err := mod.CreateMailbox(mod.ctx, "", 0); !errors.Is(err, storeDown) {
		t.Fatalf("create answered %v, want %v", err, storeDown)
	}
	provisionFailureNoMailbox(t, mod)
}

// note: a relay contract that cannot be stored fails the create after the minted
// key was stored and indexed.
func TestMintIdentityFailsWhenTheRelayContractIsNotStored(t *testing.T) {
	mod, _, _ := testIdentityModule(t)
	keys := keysOf(mod)
	storeDown := errors.New("store down")
	objects := &provisionFailureObjects{stubObjects: &stubObjects{}, err: storeDown, contractsOnly: true}
	mod.Objects = objects

	if _, err := mod.CreateMailbox(mod.ctx, "", 0); !errors.Is(err, storeDown) {
		t.Fatalf("create answered %v, want %v", err, storeDown)
	}

	if len(objects.stored) != 1 {
		t.Fatalf("%v objects stored, want the minted key alone", len(objects.stored))
	}
	key, ok := objects.stored[0].(*crypto.PrivateKey)
	if !ok {
		t.Fatalf("stored %T, want the minted private key", objects.stored[0])
	}
	if _, ok := keys.find(secp256k1.PublicKey(key)); !ok {
		t.Fatal("the minted key is not in the keyring index")
	}
	provisionFailureNoMailbox(t, mod)
}

func TestMintIdentityFailsWhenTheKeyIsNotIndexed(t *testing.T) {
	mod, _, _ := testIdentityModule(t)
	indexDown := errors.New("index down")
	mod.Crypto = &provisionFailureKeys{keyring: keysOf(mod), err: indexDown}

	if _, err := mod.CreateMailbox(mod.ctx, "", 0); !errors.Is(err, indexDown) {
		t.Fatalf("create answered %v, want %v", err, indexDown)
	}
	provisionFailureNoMailbox(t, mod)
}

// note: a relay contract the node cannot sign as its subject stores nothing.
func TestMintIdentityFailsWhenTheSubjectCannotSign(t *testing.T) {
	mod, _, _ := testIdentityModule(t)
	signDown := errors.New("sign down")
	mod.Auth = &provisionFailureAuth{Module: mod.Auth, signErr: signDown}

	if _, err := mod.CreateMailbox(mod.ctx, "", 0); !errors.Is(err, signDown) {
		t.Fatalf("create answered %v, want %v", err, signDown)
	}
	if n := len(mod.Objects.(*stubObjects).stored); n != 0 {
		t.Fatalf("%v objects stored after a failed subject signature, want none", n)
	}
	provisionFailureNoMailbox(t, mod)
}
