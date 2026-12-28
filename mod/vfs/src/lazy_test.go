package vfs

import (
	"errors"
	"io"
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
)

// The tests of creation on first use: the ticket "VFS: create an identity's VFS on first use (lazy VFS)".

// lazyFixture is a module with a repository in memory and an app that holds the hosted identity role and no VFS.
type lazyFixture struct {
	mod  *Module
	auth *fakeAuth
	app  *astral.Identity
}

func newLazyFixture(t *testing.T) *lazyFixture {
	t.Helper()

	mod, _, _ := changeTestModule(t)
	f := &lazyFixture{mod: mod, auth: mod.Auth.(*fakeAuth), app: astral.GenerateIdentity()}
	f.host(f.app)

	return f
}

// host gives id the hosted identity role.
func (f *lazyFixture) host(id *astral.Identity) {
	f.auth.clause(&apphost.HostedIdentityRole{}, id, nil)
}

// requireVFSes requires id to hold want VFSes.
func (f *lazyFixture) requireVFSes(t *testing.T, id *astral.Identity, want uint64) {
	t.Helper()

	if got, err := f.mod.db.countVolumes(id); err != nil || uint64(got) != want {
		t.Fatalf("%v holds %v VFSes, %v; want %v", id, got, err, want)
	}
}

// lazyOps are the ops that take a name and answer objects, with the error each answers on an empty VFS.
func lazyOps(mod *Module) map[string]struct {
	fn   any
	args string
	want error
} {
	const when = "2030-01-02T03:04:05Z"

	return map[string]struct {
		fn   any
		args string
		want error
	}{
		"ls":      {mod.OpLs, "path=/", nil},
		"stat":    {mod.OpStat, "path=/", nil},
		"statfs":  {mod.OpStatfs, "", nil},
		"watch":   {mod.OpWatch, "", nil},
		"write":   {mod.OpWrite, "path=/f", nil},
		"mkdir":   {mod.OpMkdir, "path=/d", nil},
		"move":    {mod.OpMove, "from=/f&to=/g", vfsapi.ErrNotFound},
		"remove":  {mod.OpRemove, "path=/f", vfsapi.ErrNotFound},
		"touch":   {mod.OpTouch, "path=/f", vfsapi.ErrNotFound},
		"chtimes": {mod.OpChtimes, "path=/f&time=" + when, vfsapi.ErrNotFound},
	}
}

// TestEveryOpCreatesTheOwnMissingVFS: criterion 1. Each op of a hosted identity on its own VFS that does not exist
// creates it, from either origin, and answers as on an empty VFS.
func TestEveryOpCreatesTheOwnMissingVFS(t *testing.T) {
	for _, origin := range []string{"", astral.OriginNetwork} {
		for _, name := range []string{defaultName, "photos"} {
			for op := range lazyOps(&Module{}) {
				t.Run(op+" "+name+" "+origin, func(t *testing.T) {
					f := newLazyFixture(t)
					o := lazyOps(f.mod)[op]

					c := manageOpen(t, o.fn, f.app, "vfs."+op+"?name="+name+"&"+o.args, origin)
					answer, err := c.next(t)
					if err != nil {
						t.Fatalf("receive: %v", err)
					}
					if e, refused := answer.(astral.Error); refused != (o.want != nil) || refused && e.Error() != o.want.Error() {
						t.Fatalf("answered %#v; want the error %v", answer, o.want)
					}

					vol, err := f.mod.db.findVolume(f.app, name)
					if err != nil || vol.RootID == 0 {
						t.Fatalf("the VFS is %+v, %v; want one with a root", vol, err)
					}
					f.requireVFSes(t, f.app, 1)
				})
			}
		}
	}

	// note: vfs.read rejects the query on every failure, so the VFS it leaves shows that it created one.
	for _, origin := range []string{"", astral.OriginNetwork} {
		t.Run("read "+origin, func(t *testing.T) {
			f := newLazyFixture(t)
			op, err := routing.NewOp(f.mod.OpRead)
			if err != nil {
				t.Fatalf("new op: %v", err)
			}

			q := astral.Launch(query.New(f.app, f.app, "vfs.read?path=/f&name=photos", nil))
			if origin != "" {
				q.Extra.Set("origin", origin)
			}
			_, out := io.Pipe()
			if _, err = op.RouteQuery(testContext(), q, out); err == nil {
				t.Fatal("a read of a file that does not exist was accepted")
			}
			if _, err = f.mod.db.findVolume(f.app, "photos"); err != nil {
				t.Fatalf("the VFS: %v", err)
			}
			f.requireVFSes(t, f.app, 1)
		})
	}
}

// TestARefusedCallCreatesNoVFS: criterion 3. An identity that is not hosted, a name that breaks the rules and a call on
// another identity's VFS create nothing, also when the caller may read that VFS.
func TestARefusedCallCreatesNoVFS(t *testing.T) {
	f := newLazyFixture(t)
	stranger, other, reader := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	f.host(other)
	f.host(reader)
	f.auth.clause(&vfsapi.ReadAction{}, reader, other)

	for name, tc := range map[string]struct {
		caller, vfs *astral.Identity
		name        string
		want        error
	}{
		"not hosted":             {stranger, stranger, defaultName, vfsapi.ErrNotPermitted},
		"invalid name":           {f.app, f.app, "a/b", vfsapi.ErrInvalidName},
		"another identity's":     {f.app, other, defaultName, vfsapi.ErrNotPermitted},
		"another's, by the node": {f.mod.identity, other, defaultName, vfsapi.ErrNoSuchVFS},
		"another's, by a reader": {reader, other, defaultName, vfsapi.ErrNoSuchVFS},
	} {
		if _, err := f.mod.vfsOf(tc.caller, tc.vfs, tc.name).volume(testContext(), accessRead); !errors.Is(err, tc.want) {
			t.Errorf("%v: %v; want %v", name, err, tc.want)
		}
	}
	for _, id := range []*astral.Identity{f.app, stranger, other, reader} {
		f.requireVFSes(t, id, 0)
	}
}

// TestCreationOnFirstUseKeepsTheVFSLimit: criterion 4.
func TestCreationOnFirstUseKeepsTheVFSLimit(t *testing.T) {
	f := newLazyFixture(t)
	f.mod.config.VFSLimit = 1

	if _, err := f.mod.Open(f.app, nil, "").Statfs(testContext()); err != nil {
		t.Fatalf("the first VFS: %v", err)
	}
	if _, err := f.mod.Open(f.app, nil, "second").Statfs(testContext()); !errors.Is(err, vfsapi.ErrNoVFSesLeft) {
		t.Fatalf("a VFS past the limit: %v; want no vfses left", err)
	}
	f.requireVFSes(t, f.app, 1)
}

// TestConcurrentFirstCallsCreateOneVFS: criterion 5.
func TestConcurrentFirstCallsCreateOneVFS(t *testing.T) {
	f := newLazyFixture(t)
	const calls = 16

	errs := make(chan error, calls)
	for range calls {
		go func() {
			_, err := f.mod.Open(f.app, nil, "").Statfs(testContext())
			errs <- err
		}()
	}
	for range calls {
		if err := <-errs; err != nil {
			t.Errorf("a concurrent first call: %v", err)
		}
	}
	f.requireVFSes(t, f.app, 1)
}

// TestAHostedIdentityCreatesItsOwnVFS: criterion 2. vfs.create by a hosted identity on itself passes from either
// origin; on another identity, and by an identity that is not hosted, it is refused and creates nothing.
func TestAHostedIdentityCreatesItsOwnVFS(t *testing.T) {
	for _, origin := range []string{"", astral.OriginNetwork} {
		f := newLazyFixture(t)
		stranger, other := astral.GenerateIdentity(), astral.GenerateIdentity()

		create := func(caller, vfs *astral.Identity) *manageCaller {
			return manageOpen(t, f.mod.OpCreate, caller, "vfs.create?name=photos&vfs="+vfs.String(), origin)
		}
		manageExpect[*astral.Ack](t, create(f.app, f.app))
		f.requireVFSes(t, f.app, 1)

		manageExpectError(t, create(f.app, other), vfsapi.ErrNotPermitted)
		manageExpectError(t, create(stranger, stranger), vfsapi.ErrNotPermitted)
		f.requireVFSes(t, other, 0)
		f.requireVFSes(t, stranger, 0)
	}
}
