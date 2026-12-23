package messaging

import (
	"errors"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// note: provisionFailureObjects is a stubObjects whose Store answers err.
type provisionFailureObjects struct {
	*stubObjects
	err error
}

func (o *provisionFailureObjects) Store(ctx *astral.Context, repo objectsmod.Repository, obj astral.Object) (*astral.ObjectID, error) {
	if o.err != nil {
		return nil, o.err
	}
	return o.stubObjects.Store(ctx, repo, obj)
}

// note: provisionFailureAuth is the test module's auth with injectable failures:
// SignContract answers signErr, and IndexContract answers indexErr for a
// contract carrying a hosted mailbox role clause.
type provisionFailureAuth struct {
	authmod.Module
	signErr  error
	indexErr error
}

func (a *provisionFailureAuth) SignContract(ctx *astral.Context, sc *auth.SignedContract) error {
	if a.signErr != nil {
		return a.signErr
	}
	return a.Module.SignContract(ctx, sc)
}

func (a *provisionFailureAuth) IndexContract(ctx *astral.Context, sc *auth.SignedContract) error {
	hosting := len(sc.HasClause(messaging.HostedMailboxRole{}.ObjectType())) != 0
	if a.indexErr != nil && hosting {
		return a.indexErr
	}
	return a.Module.IndexContract(ctx, sc)
}

// note: a hosting contract needs the subject's signature, so an identity whose
// key the node does not hold gets no contract and no entry.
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

func TestSignHostingFailsWhenTheContractIsNotSigned(t *testing.T) {
	mod, _, _ := testIdentityModule(t)
	identity := keysOf(mod).mint()
	signDown := errors.New("sign down")
	mod.Auth = &provisionFailureAuth{Module: mod.Auth, signErr: signDown}

	entry, err := mod.signHosting(mod.ctx, identity)
	if !errors.Is(err, signDown) {
		t.Fatalf("sign hosting answered %v, want %v", err, signDown)
	}
	if entry != (mailbox{}) {
		t.Fatalf("sign hosting answered entry %+v, want none", entry)
	}
	if n := len(mod.Objects.(*stubObjects).stored); n != 0 {
		t.Fatalf("%v objects stored after a failed signature, want none", n)
	}
}
