package vfs

import (
	"errors"
	"testing"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

type authFixture struct {
	mod    *Module
	auth   *fakeAuth
	vfs    *astral.Identity
	caller *astral.Identity
}

func newAuthFixture(t *testing.T) *authFixture {
	t.Helper()

	f := &authFixture{
		mod:    testModule(t),
		vfs:    astral.GenerateIdentity(),
		caller: astral.GenerateIdentity(),
	}
	f.auth = f.mod.Auth.(*fakeAuth)
	createVFS(t, f.mod, f.vfs)

	return f
}

func (f *authFixture) authorize(vfs, caller *astral.Identity, want access) error {
	_, err := f.mod.vfsOf(caller, vfs, defaultName).volume(testContext(), want)

	return err
}

func TestAuthorizeVFSIdentityAndNodeNeedNoClause(t *testing.T) {
	f := newAuthFixture(t)

	for name, caller := range map[string]*astral.Identity{"vfs": f.vfs, "node": f.mod.identity} {
		for _, want := range []access{accessRead, accessWrite} {
			if err := f.authorize(f.vfs, caller, want); err != nil {
				t.Errorf("%s, access %v: %v", name, want, err)
			}
		}
	}
}

func TestAuthorizeZeroCallerIsNeverAllowed(t *testing.T) {
	f := newAuthFixture(t)
	zero := &astral.Identity{}

	// even a clause naming the zero identity does not help it
	f.auth.clause(&vfsapi.ReadAction{}, zero, f.vfs)

	for _, caller := range []*astral.Identity{nil, zero} {
		if err := f.authorize(f.vfs, caller, accessRead); !errors.Is(err, vfsapi.ErrNotPermitted) {
			t.Errorf("caller %v = %v, want not permitted", caller, err)
		}
	}

	// and the zero VFS identity is never a VFS of the caller
	if err := f.authorize(zero, zero, accessRead); !errors.Is(err, vfsapi.ErrNotPermitted) {
		t.Errorf("zero caller on the zero VFS = %v, want not permitted", err)
	}
}

func TestAuthorizeAsksAuthForTheClauseWithTheVFS(t *testing.T) {
	f := newAuthFixture(t)

	f.auth.clause(&vfsapi.ReadAction{}, f.caller, f.vfs)
	if err := f.authorize(f.vfs, f.caller, accessRead); err != nil {
		t.Fatalf("read permit holder: %v", err)
	}

	last := f.auth.asked[len(f.auth.asked)-1].(*vfsapi.ReadAction)
	if !last.Actor().IsEqual(f.caller) || !last.VFSID.IsEqual(f.vfs) {
		t.Fatalf("asked %v for %v, want caller %v on %v", last.Actor(), last.VFSID, f.caller, f.vfs)
	}

	f.auth.clause(&vfsapi.WriteAction{}, f.caller, f.vfs)
	if err := f.authorize(f.vfs, f.caller, accessWrite); err != nil {
		t.Fatalf("write permit holder: %v", err)
	}
	if _, ok := f.auth.asked[len(f.auth.asked)-1].(*vfsapi.WriteAction); !ok {
		t.Fatal("a write was not asked as a write action")
	}
}

func TestAuthorizeWriteDoesNotImplyRead(t *testing.T) {
	f := newAuthFixture(t)

	f.auth.clause(&vfsapi.WriteAction{}, f.caller, f.vfs)

	if err := f.authorize(f.vfs, f.caller, accessWrite); err != nil {
		t.Errorf("write with a write permit: %v", err)
	}
	if err := f.authorize(f.vfs, f.caller, accessRead); !errors.Is(err, vfsapi.ErrNotPermitted) {
		t.Errorf("read with only a write permit = %v, want not permitted", err)
	}

	g := newAuthFixture(t)
	g.auth.clause(&vfsapi.ReadAction{}, g.caller, g.vfs)
	if err := g.authorize(g.vfs, g.caller, accessWrite); !errors.Is(err, vfsapi.ErrNotPermitted) {
		t.Errorf("write with only a read permit = %v, want not permitted", err)
	}
}

func TestAuthorizeClauseIsForOneVFS(t *testing.T) {
	f := newAuthFixture(t)
	other := astral.GenerateIdentity()
	createVFS(t, f.mod, other)

	f.auth.clause(&vfsapi.ReadAction{}, f.caller, f.vfs)

	if err := f.authorize(other, f.caller, accessRead); !errors.Is(err, vfsapi.ErrNotPermitted) {
		t.Errorf("a permit for one VFS opened another: %v", err)
	}
}

func TestAuthorizeStrangerIsRefused(t *testing.T) {
	f := newAuthFixture(t)

	for _, want := range []access{accessRead, accessWrite} {
		if err := f.authorize(f.vfs, f.caller, want); !errors.Is(err, vfsapi.ErrNotPermitted) {
			t.Errorf("stranger, access %v = %v, want not permitted", want, err)
		}
	}
}

func TestAuthorizeChecksAuthorizationBeforeExistence(t *testing.T) {
	f := newAuthFixture(t)
	missing := astral.GenerateIdentity()

	// a stranger learns nothing about whether a VFS exists
	if err := f.authorize(missing, f.caller, accessRead); !errors.Is(err, vfsapi.ErrNotPermitted) {
		t.Errorf("stranger on a missing VFS = %v, want not permitted", err)
	}

	// an authorized caller learns it
	if err := f.authorize(missing, f.mod.identity, accessRead); !errors.Is(err, vfsapi.ErrNoSuchVFS) {
		t.Errorf("the node on a missing VFS = %v, want no such vfs", err)
	}
	if err := f.authorize(missing, missing, accessWrite); !errors.Is(err, vfsapi.ErrNotPermitted) {
		t.Errorf("the identity of a missing VFS = %v, want not permitted: it holds no vfs.owner_role", err)
	}
}

func TestAuthorizeReturnsTheVolume(t *testing.T) {
	f := newAuthFixture(t)

	vol, err := f.mod.vfsOf(f.vfs, f.vfs, defaultName).volume(testContext(), accessRead)
	if err != nil || vol == nil || !vol.Identity.IsEqual(f.vfs) {
		t.Fatalf("authorizeVFS = %+v, %v", vol, err)
	}
}
