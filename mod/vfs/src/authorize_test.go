package vfs

import (
	"errors"
	"slices"
	"testing"

	apiauth "github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

type authFixture struct {
	mod    *Module
	auth   *fakeAuth
	vfs    *astral.Identity
	user   *astral.Identity
	caller *astral.Identity
}

func newAuthFixture(t *testing.T) *authFixture {
	t.Helper()

	f := &authFixture{
		mod:    testModule(t),
		auth:   newFakeAuth(),
		vfs:    astral.GenerateIdentity(),
		user:   astral.GenerateIdentity(),
		caller: astral.GenerateIdentity(),
	}
	f.mod.Auth = f.auth
	f.mod.User = fakeUser{id: f.user}
	createVFS(t, f.mod, f.vfs)

	return f
}

func (f *authFixture) authorize(vfs, caller *astral.Identity, want access) error {
	_, err := f.mod.authorizeVFS(testContext(), caller, vfs, want)

	return err
}

func TestAuthorizeVFSIdentityNeedsNoPermit(t *testing.T) {
	f := newAuthFixture(t)

	for _, want := range []access{accessRead, accessWrite} {
		if err := f.authorize(f.vfs, f.vfs, want); err != nil {
			t.Errorf("the VFS identity, access %d: %v", want, err)
		}
	}
	if len(f.auth.asked) != 0 {
		t.Errorf("the auth module was asked %d times for the VFS identity", len(f.auth.asked))
	}
}

func TestAuthorizeRootCallersNeedNoPermit(t *testing.T) {
	f := newAuthFixture(t)

	for name, caller := range map[string]*astral.Identity{"node": f.mod.identity, "user": f.user} {
		for _, want := range []access{accessRead, accessWrite} {
			if err := f.authorize(f.vfs, caller, want); err != nil {
				t.Errorf("%s, access %d: %v", name, want, err)
			}
		}
	}
	if len(f.auth.asked) != 0 {
		t.Errorf("the auth module was asked %d times for root callers", len(f.auth.asked))
	}
}

func TestAuthorizeRootCallerWithoutUserModule(t *testing.T) {
	f := newAuthFixture(t)
	f.mod.User = nil

	if err := f.authorize(f.vfs, f.mod.identity, accessWrite); err != nil {
		t.Errorf("node without a user module: %v", err)
	}
	if err := f.authorize(f.vfs, f.user, accessRead); !errors.Is(err, vfsapi.ErrNotPermitted) {
		t.Errorf("the user identity without a user module = %v, want not permitted", err)
	}
}

func TestAuthorizeZeroUserIdentityIsNotARootCaller(t *testing.T) {
	f := newAuthFixture(t)
	f.mod.User = fakeUser{id: &astral.Identity{}}

	if err := f.authorize(f.vfs, nil, accessRead); !errors.Is(err, vfsapi.ErrNotPermitted) {
		t.Errorf("zero caller = %v, want not permitted", err)
	}
	if err := f.authorize(f.vfs, f.mod.identity, accessRead); err != nil {
		t.Errorf("the node stays a root caller: %v", err)
	}
}

func TestAuthorizeZeroCallerIsNeverAllowed(t *testing.T) {
	f := newAuthFixture(t)
	zero := &astral.Identity{}

	// even a permit naming the zero identity does not help it
	f.auth.permit(&vfsapi.ReadAction{}, zero, f.vfs)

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

func TestAuthorizeAsksAuthForThePermitWithTheVFS(t *testing.T) {
	f := newAuthFixture(t)

	f.auth.permit(&vfsapi.ReadAction{}, f.caller, f.vfs)
	if err := f.authorize(f.vfs, f.caller, accessRead); err != nil {
		t.Fatalf("read permit holder: %v", err)
	}

	last := f.auth.asked[len(f.auth.asked)-1].(*vfsapi.ReadAction)
	if !last.Actor().IsEqual(f.caller) || !last.VFSID.IsEqual(f.vfs) {
		t.Fatalf("asked %v for %v, want caller %v on %v", last.Actor(), last.VFSID, f.caller, f.vfs)
	}

	f.auth.permit(&vfsapi.WriteAction{}, f.caller, f.vfs)
	if err := f.authorize(f.vfs, f.caller, accessWrite); err != nil {
		t.Fatalf("write permit holder: %v", err)
	}
	if _, ok := f.auth.asked[len(f.auth.asked)-1].(*vfsapi.WriteAction); !ok {
		t.Fatal("a write was not asked as a write action")
	}
}

func TestAuthorizeWriteDoesNotImplyRead(t *testing.T) {
	f := newAuthFixture(t)

	f.auth.permit(&vfsapi.WriteAction{}, f.caller, f.vfs)

	if err := f.authorize(f.vfs, f.caller, accessWrite); err != nil {
		t.Errorf("write with a write permit: %v", err)
	}
	if err := f.authorize(f.vfs, f.caller, accessRead); !errors.Is(err, vfsapi.ErrNotPermitted) {
		t.Errorf("read with only a write permit = %v, want not permitted", err)
	}

	g := newAuthFixture(t)
	g.auth.permit(&vfsapi.ReadAction{}, g.caller, g.vfs)
	if err := g.authorize(g.vfs, g.caller, accessWrite); !errors.Is(err, vfsapi.ErrNotPermitted) {
		t.Errorf("write with only a read permit = %v, want not permitted", err)
	}
}

func TestAuthorizePermitIsForOneVFS(t *testing.T) {
	f := newAuthFixture(t)
	other := astral.GenerateIdentity()
	createVFS(t, f.mod, other)

	f.auth.permit(&vfsapi.ReadAction{}, f.caller, f.vfs)

	if err := f.authorize(other, f.caller, accessRead); !errors.Is(err, vfsapi.ErrNotPermitted) {
		t.Errorf("a permit for one VFS opened another: %v", err)
	}
}

func TestAuthorizeStrangerIsRefused(t *testing.T) {
	f := newAuthFixture(t)

	for _, want := range []access{accessRead, accessWrite} {
		if err := f.authorize(f.vfs, f.caller, want); !errors.Is(err, vfsapi.ErrNotPermitted) {
			t.Errorf("stranger, access %d = %v, want not permitted", want, err)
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
	if err := f.authorize(missing, f.user, accessRead); !errors.Is(err, vfsapi.ErrNoSuchVFS) {
		t.Errorf("root caller on a missing VFS = %v, want no such vfs", err)
	}
	if err := f.authorize(missing, missing, accessWrite); !errors.Is(err, vfsapi.ErrNoSuchVFS) {
		t.Errorf("the identity of a missing VFS = %v, want no such vfs", err)
	}
}

func TestAuthorizeReturnsTheVolume(t *testing.T) {
	f := newAuthFixture(t)

	vol, err := f.mod.authorizeVFS(testContext(), f.vfs, f.vfs, accessRead)
	if err != nil || vol == nil || !vol.Identity.IsEqual(f.vfs) {
		t.Fatalf("authorizeVFS = %+v, %v", vol, err)
	}
}

func TestAuthorizeManage(t *testing.T) {
	f := newAuthFixture(t)

	for name, caller := range map[string]*astral.Identity{"node": f.mod.identity, "user": f.user} {
		if err := f.mod.authorizeManage(testContext(), caller); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	// the VFS identity is no manager
	if err := f.mod.authorizeManage(testContext(), f.vfs); !errors.Is(err, vfsapi.ErrNotPermitted) {
		t.Errorf("VFS identity = %v, want not permitted", err)
	}
	if err := f.mod.authorizeManage(testContext(), nil); !errors.Is(err, vfsapi.ErrNotPermitted) {
		t.Errorf("zero caller = %v, want not permitted", err)
	}

	f.auth.permit(&vfsapi.ManageAction{}, f.caller, nil)
	if err := f.mod.authorizeManage(testContext(), f.caller); err != nil {
		t.Errorf("manage permit holder: %v", err)
	}
	if _, ok := f.auth.asked[len(f.auth.asked)-1].(*vfsapi.ManageAction); !ok {
		t.Error("the permit was not asked as a manage action")
	}
}

// askedPath is one action the auth module was asked: its kind, read or write, and its path.
type askedPath struct {
	write bool
	path  string
}

// askedPaths returns the read and write actions the auth module was asked, in order.
func askedPaths(asked []apiauth.ActionObject) (list []askedPath) {
	for _, action := range asked {
		switch v := action.(type) {
		case *vfsapi.ReadAction:
			list = append(list, askedPath{path: string(v.Path)})
		case *vfsapi.WriteAction:
			list = append(list, askedPath{write: true, path: string(v.Path)})
		}
	}

	return list
}

// pathAuth records every action as fakeAuth does, and allows each one unless it names the path refuse.
type pathAuth struct {
	*fakeAuth
	refuse string
}

func (a *pathAuth) Authorize(_ *astral.Context, action apiauth.ActionObject) bool {
	a.asked = append(a.asked, action)

	for _, p := range askedPaths([]apiauth.ActionObject{action}) {
		if p.path == a.refuse {
			return false
		}
	}

	return true
}

// TestAuthorizeAsksEachOpWithItsPath: each op asks the action of its access with the path as the query names it,
// before it parses the path. A stranger is refused at the first action, so move records its first path here.
func TestAuthorizeAsksEachOpWithItsPath(t *testing.T) {
	f := newReadOpsFixture(t)
	stranger := astral.GenerateIdentity()

	cases := []struct {
		name string
		fn   any
		kv   []string
		want askedPath
	}{
		{"ls", f.mod.OpLs, []string{"path", "/a"}, askedPath{path: "/a"}},
		{"ls without a path", f.mod.OpLs, nil, askedPath{path: ""}},
		{"stat", f.mod.OpStat, []string{"path", "/a/b"}, askedPath{path: "/a/b"}},
		{"stat of an invalid path", f.mod.OpStat, []string{"path", "no-slash"}, askedPath{path: "no-slash"}},
		{"statfs", f.mod.OpStatfs, nil, askedPath{path: ""}},
		{"read", f.mod.OpRead, []string{"path", "/swarmstate/../x"}, askedPath{path: "/swarmstate/../x"}},
		{"write", f.mod.OpWrite, []string{"path", "/w"}, askedPath{write: true, path: "/w"}},
		{"mkdir", f.mod.OpMkdir, []string{"path", "/m/n"}, askedPath{write: true, path: "/m/n"}},
		{"remove", f.mod.OpRemove, []string{"path", "/r"}, askedPath{write: true, path: "/r"}},
		{"touch", f.mod.OpTouch, []string{"path", "/t"}, askedPath{write: true, path: "/t"}},
		{"move", f.mod.OpMove, []string{"from", "/from", "to", "/to"}, askedPath{write: true, path: "/from"}},
	}

	for _, tc := range cases {
		f.auth.asked = nil
		readOpsRoute(t, tc.fn, stranger, readOpsQuery(tc.name, append([]string{"vfs", f.vfs.String()}, tc.kv...)...))

		got := askedPaths(f.auth.asked)
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s asked %+v, want one %+v", tc.name, got, tc.want)
		}
		if len(f.auth.asked) == 1 && !f.auth.asked[0].Actor().IsEqual(stranger) {
			t.Errorf("%s asked for %v, want the caller", tc.name, f.auth.asked[0].Actor())
		}
	}
}

// TestMoveAsksAWriteForEachPath: a move asks a write for its source, then for its target, and a refusal of either
// alone refuses the move and changes nothing.
func TestMoveAsksAWriteForEachPath(t *testing.T) {
	both := []askedPath{{write: true, path: "/f"}, {write: true, path: "/g"}}

	for _, tc := range []struct {
		refuse string
		asked  []askedPath
	}{
		{"/g", both},
		{"/f", both[:1]},
	} {
		mod, vol, _ := changeTestModule(t)
		auth := &pathAuth{fakeAuth: newFakeAuth(), refuse: tc.refuse}
		mod.Auth = auth
		addFile(t, mod, vol, vol.RootID, "f", "x")
		caller := astral.GenerateIdentity()
		args := map[string]any{"vfs": vol.Identity.String(), "from": "/f", "to": "/g"}

		changeTestErr(t, changeTestRoute(t, mod.OpMove, caller, args).receive(), vfsapi.ErrNotPermitted)

		if got := askedPaths(auth.asked); !slices.Equal(got, tc.asked) {
			t.Errorf("refusing %s: asked %+v, want %+v", tc.refuse, got, tc.asked)
		}
		if changeTestFind(t, mod, vol, "/f") == nil || changeTestFind(t, mod, vol, "/g") != nil {
			t.Errorf("refusing %s: the refused move changed the VFS", tc.refuse)
		}
	}

	mod, vol, _ := changeTestModule(t)
	auth := &pathAuth{fakeAuth: newFakeAuth(), refuse: "/none"}
	mod.Auth = auth
	addFile(t, mod, vol, vol.RootID, "f", "x")
	args := map[string]any{"vfs": vol.Identity.String(), "from": "/f", "to": "/g"}

	if _, ok := changeTestRoute(t, mod.OpMove, astral.GenerateIdentity(), args).receive().(*vfsapi.Entry); !ok {
		t.Fatal("a move with both paths allowed answered no entry")
	}
	if got := askedPaths(auth.asked); !slices.Equal(got, both) {
		t.Errorf("an allowed move asked %+v, want %+v", got, both)
	}
}

// TestStatfsAndSeeObjectsAskAnEmptyPath: statfs and a read by ObjectID name no path, so each asks one read with an
// empty path.
func TestStatfsAndSeeObjectsAskAnEmptyPath(t *testing.T) {
	r := newReadOpsFixture(t)
	stranger := astral.GenerateIdentity()

	r.run(t, "statfs", stranger, "vfs", r.vfs.String()).wantError(t, vfsapi.ErrNotPermitted)
	if got := askedPaths(r.auth.asked); !slices.Equal(got, []askedPath{{}}) {
		t.Errorf("statfs asked %+v, want one read with an empty path", got)
	}

	s := newSeeFixture(t)
	if s.see(stranger, s.file) {
		t.Fatal("a stranger sees a file by ObjectID")
	}

	got := askedPaths(s.auth.asked)
	if !slices.Equal(got, []askedPath{{}}) {
		t.Fatalf("see objects asked %+v, want one read with an empty path", got)
	}
	if read := s.auth.asked[0].(*vfsapi.ReadAction); !read.VFSID.IsEqual(s.vfs) {
		t.Errorf("see objects asked for VFS %v, want %v", read.VFSID, s.vfs)
	}
}
