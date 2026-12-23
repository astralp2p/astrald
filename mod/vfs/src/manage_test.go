package vfs

import (
	"errors"
	"io"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

const manageWait = 2 * time.Second

// manageAuth answers the rows of the module and of the user, then the clauses as the auth module evaluates them:
// the type of the action must match and the constraints of the clause pass through the action. The user's rows
// stand in for those of mod/user.
type manageAuth struct {
	authmod.Module
	rows    []authmod.TypedHandler
	clauses map[string][]*authapi.Clause
}

func newManageAuth(mod *Module, user *astral.Identity) *manageAuth {
	isUser := func(_ *astral.Context, a authapi.Authorizable) bool { return a.Actor().IsEqual(user) }
	rows := append(mod.Authorizers(),
		authmod.Func[*vfsapi.ReadAction](isUser),
		authmod.Func[*vfsapi.WriteAction](isUser),
		authmod.Func[*vfsapi.ManageAction](isUser),
	)
	return &manageAuth{rows: rows, clauses: map[string][]*authapi.Clause{}}
}

func (a *manageAuth) grant(actor *astral.Identity, p *authapi.Clause) {
	a.clauses[actor.String()] = append(a.clauses[actor.String()], p)
}

func (a *manageAuth) Authorize(ctx *astral.Context, action authapi.Authorizable) bool {
	for _, h := range a.rows {
		if h.ActionType() == action.ObjectType() && h.Authorize(ctx, action) {
			return true
		}
	}
	for _, p := range a.clauses[action.Actor().String()] {
		if p.Allows(action) {
			return true
		}
	}

	return false
}

// NewAuthorizeAsk answers an asker that refuses every question.
func (a *manageAuth) NewAuthorizeAsk(string, time.Duration) (authapi.AuthorizeAsk, error) {
	return &fakeEvaluator{}, nil
}

// manageFixture is a module with one user, one clause holder and a manage-aware auth module.
type manageFixture struct {
	mod    *Module
	auth   *manageAuth
	user   *astral.Identity
	holder *astral.Identity
}

func newManageFixture(t *testing.T) *manageFixture {
	t.Helper()

	f := &manageFixture{
		mod:    testModule(t),
		user:   astral.GenerateIdentity(),
		holder: astral.GenerateIdentity(),
	}
	f.auth = newManageAuth(f.mod, f.user)
	f.mod.Auth = f.auth
	f.auth.grant(f.holder, &authapi.Clause{Type: astral.String8((&vfsapi.ManageAction{}).ObjectType())})

	return f
}

// manageCaller is the caller's end of one query.
type manageCaller struct {
	ch   *channel.Channel
	conn io.WriteCloser
	in   *io.PipeReader
}

type manageConn struct {
	io.Reader
	io.Writer
}

// manageOpen runs an operation as caller with the origin of the query and returns the caller's end.
func manageOpen(t *testing.T, fn any, caller *astral.Identity, queryString string, origin string) *manageCaller {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithCancel()
	t.Cleanup(cancel)

	q := astral.Launch(query.New(caller, caller, queryString, nil))
	if origin != "" {
		q.Extra.Set("origin", origin)
	}

	in, out := io.Pipe()
	conn, err := op.RouteQuery(ctx, q, out)
	if err != nil {
		t.Fatalf("%s: %v", queryString, err)
	}

	c := &manageCaller{ch: channel.New(manageConn{in, conn}, channel.WithLockedWrites()), conn: conn, in: in}
	t.Cleanup(func() {
		c.conn.Close()
		c.in.Close()
	})

	return c
}

// next returns the next object of the answer, or the read error.
func (c *manageCaller) next(t *testing.T) (astral.Object, error) {
	t.Helper()

	type received struct {
		obj astral.Object
		err error
	}
	got := make(chan received, 1)
	go func() {
		obj, err := c.ch.Receive()
		got <- received{obj, err}
	}()

	select {
	case r := <-got:
		return r.obj, r.err
	case <-time.After(manageWait):
		t.Fatal("nothing received")
		return nil, nil
	}
}

func manageExpect[T astral.Object](t *testing.T, c *manageCaller) T {
	t.Helper()

	obj, err := c.next(t)
	if err != nil {
		t.Fatalf("receive: %v", err)
	}

	v, ok := obj.(T)
	if !ok {
		var zero T
		t.Fatalf("received %s %v, want %T", obj.ObjectType(), obj, zero)
	}

	return v
}

// manageExpectError reads one answer and requires it to be the error.
func manageExpectError(t *testing.T, c *manageCaller, want astral.Error) {
	t.Helper()

	e := manageExpect[astral.Error](t, c)
	if e.Error() != want.Error() {
		t.Fatalf("answered error %q, want %q", e.Error(), want.Error())
	}
}

// manageOps runs the three manage operations as caller and returns one caller end for each.
func (f *manageFixture) manageOps(t *testing.T, caller *astral.Identity, origin string, target *astral.Identity) map[string]*manageCaller {
	t.Helper()

	vfs := target.String()

	return map[string]*manageCaller{
		"volumes":   manageOpen(t, f.mod.OpVolumes, caller, "vfs.volumes", origin),
		"create":    manageOpen(t, f.mod.OpCreate, caller, "vfs.create?vfs="+vfs, origin),
		"set_quota": manageOpen(t, f.mod.OpSetQuota, caller, "vfs.set_quota?vfs="+vfs+"&bytes=5&inodes=6", origin),
	}
}

func TestManageOperationsAllowTheNodeAndTheUser(t *testing.T) {
	f := newManageFixture(t)
	target := astral.GenerateIdentity()
	createVFS(t, f.mod, target)

	for name, caller := range map[string]*astral.Identity{"node": f.mod.identity, "user": f.user} {
		for op, c := range f.manageOps(t, caller, "", target) {
			obj, err := c.next(t)
			if err != nil {
				t.Fatalf("%s %s: %v", name, op, err)
			}
			if e, isErr := obj.(astral.Error); isErr {
				t.Errorf("%s %s answered %v", name, op, e)
			}
		}
	}
}

func TestManageOperationsAllowAClauseHolder(t *testing.T) {
	f := newManageFixture(t)
	target := astral.GenerateIdentity()
	createVFS(t, f.mod, target)

	for op, c := range f.manageOps(t, f.holder, "", target) {
		obj, err := c.next(t)
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		if e, isErr := obj.(astral.Error); isErr {
			t.Errorf("%s answered %v", op, e)
		}
	}
}

func TestManageOperationsRefuseACallerWithoutAClause(t *testing.T) {
	f := newManageFixture(t)
	stranger := astral.GenerateIdentity()
	target := astral.GenerateIdentity()
	createVFS(t, f.mod, target)

	for op, c := range f.manageOps(t, stranger, "", target) {
		t.Run(op, func(t *testing.T) { manageExpectError(t, c, vfsapi.ErrNotPermitted) })
	}
}

func TestManageOperationsRefuseAClauseForAnotherAction(t *testing.T) {
	f := newManageFixture(t)
	target := astral.GenerateIdentity()
	createVFS(t, f.mod, target)

	writer := astral.GenerateIdentity()
	f.auth.grant(writer, &authapi.Clause{Type: astral.String8((&vfsapi.WriteAction{}).ObjectType())})

	for op, c := range f.manageOps(t, writer, "", target) {
		t.Run(op, func(t *testing.T) { manageExpectError(t, c, vfsapi.ErrNotPermitted) })
	}
}

// A query from the network is refused for every caller, the node, the user and a clause holder included.
func TestManageOperationsRefuseTheNetwork(t *testing.T) {
	f := newManageFixture(t)
	target := astral.GenerateIdentity()
	existing := astral.GenerateIdentity()
	createVFS(t, f.mod, existing)

	for name, caller := range map[string]*astral.Identity{"node": f.mod.identity, "user": f.user, "holder": f.holder} {
		callers := map[string]*manageCaller{
			"volumes":   manageOpen(t, f.mod.OpVolumes, caller, "vfs.volumes", astral.OriginNetwork),
			"create":    manageOpen(t, f.mod.OpCreate, caller, "vfs.create?vfs="+target.String(), astral.OriginNetwork),
			"set_quota": manageOpen(t, f.mod.OpSetQuota, caller, "vfs.set_quota?vfs="+existing.String()+"&bytes=5&inodes=6", astral.OriginNetwork),
		}

		for op, c := range callers {
			t.Run(name+" "+op, func(t *testing.T) { manageExpectError(t, c, vfsapi.ErrNotPermitted) })
		}
	}

	if _, err := f.mod.db.findVolume(target, defaultName); err != vfsapi.ErrNoSuchVFS {
		t.Errorf("a refused vfs.create created the VFS: %v", err)
	}

	if got := limitsOf(t, f.mod, existing); got != f.mod.config.identityLimits() {
		t.Errorf("a refused vfs.set_quota changed the limits to %+v", got)
	}
}

func TestVolumesStreamsInfoThenEOS(t *testing.T) {
	f := newManageFixture(t)

	// no VFS: eos alone
	c := manageOpen(t, f.mod.OpVolumes, f.mod.identity, "vfs.volumes", "")
	manageExpect[*astral.EOS](t, c)

	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	volA := createVFS(t, f.mod, a)
	volB := createVFS(t, f.mod, b)

	// a has the file "x" and the file "y" with the same content, and a folder; b is empty
	addFile(t, f.mod, volA, volA.RootID, "x", "hello\n")
	addFile(t, f.mod, volA, volA.RootID, "y", "hello\n")
	folder := addFolder(t, f.mod, volA, volA.RootID, "d")
	addFile(t, f.mod, volA, folder.ID, "z", "abc")

	c = manageOpen(t, f.mod.OpVolumes, f.user, "vfs.volumes", "")

	infoA := manageExpect[*vfsapi.Info](t, c)
	infoB := manageExpect[*vfsapi.Info](t, c)
	manageExpect[*astral.EOS](t, c)

	if !infoA.VFS.IsEqual(a) || !infoB.VFS.IsEqual(b) {
		t.Fatalf("volumes in the order %v, %v; want %v, %v", infoA.VFS, infoB.VFS, a, b)
	}

	rootA, err := f.mod.folderObjectID(volA.ID, volA.RootID)
	if err != nil {
		t.Fatalf("root: %v", err)
	}

	// note: a holds one VFS, so the identity's totals are the usage of that VFS.
	usage := astral.Uint64(len("hello\n") + len("abc"))
	want := vfsapi.Info{
		VFS: a, Root: rootA,
		Usage: usage, Quota: astral.Uint64(defaultByteLimit),
		Inodes: 4, InodeLimit: astral.Uint64(defaultInodeLimit),
		VFSUsage: usage, VFSInodes: 4, VFSCount: 1, VFSLimit: astral.Uint64(defaultVFSLimit),
	}
	if infoA.Root != want.Root || infoA.Usage != want.Usage || infoA.Quota != want.Quota ||
		infoA.Inodes != want.Inodes || infoA.InodeLimit != want.InodeLimit || infoA.VFSUsage != want.VFSUsage ||
		infoA.VFSInodes != want.VFSInodes || infoA.VFSCount != want.VFSCount || infoA.VFSLimit != want.VFSLimit {
		t.Errorf("info of a = %+v, want %+v", *infoA, want)
	}

	rootB, _ := f.mod.folderObjectID(volB.ID, volB.RootID)
	if infoB.Root != rootB || infoB.Usage != 0 || infoB.Inodes != 0 || infoB.VFSUsage != 0 || infoB.VFSCount != 1 {
		t.Errorf("info of b = %+v, want root %v, no usage, no inodes, one VFS", *infoB, rootB)
	}
}

// TestCreateIsIdempotentAndStoresNoLimits: vfs.create stores no limits, so the identity follows the config as it
// is when a limit is read; a second create changes nothing and answers ack even at the VFS limit.
func TestCreateIsIdempotentAndStoresNoLimits(t *testing.T) {
	f := newManageFixture(t)
	f.mod.config = Config{ByteLimit: 123, InodeLimit: 45, VFSLimit: 1}
	id := astral.GenerateIdentity()

	manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpCreate, f.user, "vfs.create?vfs="+id.String(), ""))

	vol, err := f.mod.db.findVolume(id, defaultName)
	if err != nil {
		t.Fatalf("findVolume: %v", err)
	}
	if info := infoOf(t, f.mod, vol); info.Quota != 123 || info.InodeLimit != 45 || info.VFSLimit != 1 {
		t.Errorf("limits %d, %d and %d, want the configured 123, 45 and 1", info.Quota, info.InodeLimit,
			info.VFSLimit)
	}

	// a second create changes nothing: the file and the root stay, and the limits follow the new config
	addFile(t, f.mod, vol, vol.RootID, "keep", "content")
	f.mod.config = Config{ByteLimit: 999, InodeLimit: 99, VFSLimit: 1}
	manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpCreate, f.holder, "vfs.create?vfs="+id.String(), ""))

	again, err := f.mod.db.findVolume(id, defaultName)
	if err != nil {
		t.Fatalf("findVolume: %v", err)
	}
	if again.ID != vol.ID || again.RootID != vol.RootID {
		t.Errorf("a second create changed the VFS: %+v, was %+v", again, vol)
	}
	if info := infoOf(t, f.mod, again); info.Quota != 999 || info.InodeLimit != 99 {
		t.Errorf("limits %d and %d, want the new config's 999 and 99", info.Quota, info.InodeLimit)
	}
	if _, err := f.mod.db.findChild(vol.RootID, "keep"); err != nil {
		t.Errorf("a second create lost an entry: %v", err)
	}
}

func TestCreateRefusesTheZeroIdentity(t *testing.T) {
	f := newManageFixture(t)

	for _, caller := range []*astral.Identity{f.mod.identity, f.user} {
		c := manageOpen(t, f.mod.OpCreate, caller, "vfs.create?vfs="+(&astral.Identity{}).String(), "")
		manageExpectError(t, c, vfsapi.ErrNotPermitted)
	}

	if volumes, err := f.mod.db.listVolumes(); err != nil || len(volumes) != 0 {
		t.Errorf("volumes %v, %v; want none", volumes, err)
	}
}

// TestSetQuotaSetsTheIdentityLimits: vfs.set_quota sets the three limits of an identity, and a call that gives
// none changes nothing.
func TestSetQuotaSetsTheIdentityLimits(t *testing.T) {
	f := newManageFixture(t)
	id := astral.GenerateIdentity()
	createVFS(t, f.mod, id)

	manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpSetQuota, f.user, "vfs.set_quota?vfs="+id.String()+"&bytes=100&inodes=7&vfses=3", ""))

	if got := limitsOf(t, f.mod, id); got != (identityLimits{Bytes: 100, Inodes: 7, VFSes: 3}) {
		t.Errorf("limits %+v, want 100, 7 and 3", got)
	}

	// a limit left out stays as it is
	manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpSetQuota, f.user, "vfs.set_quota?vfs="+id.String(), ""))

	if got := limitsOf(t, f.mod, id); got != (identityLimits{Bytes: 100, Inodes: 7, VFSes: 3}) {
		t.Errorf("limits %+v, want 100, 7 and 3 still", got)
	}
}

// A limit below usage is accepted. It removes nothing.
func TestSetQuotaBelowUsageRemovesNothing(t *testing.T) {
	f := newManageFixture(t)
	id := astral.GenerateIdentity()
	vol := createVFS(t, f.mod, id)
	addFile(t, f.mod, vol, vol.RootID, "a", "0123456789")
	addFolder(t, f.mod, vol, vol.RootID, "d")
	addFile(t, f.mod, vol, vol.RootID, "b", "abcdef")

	manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpSetQuota, f.user, "vfs.set_quota?vfs="+id.String()+"&bytes=1&inodes=1&vfses=1", ""))

	if got := limitsOf(t, f.mod, id); got != (identityLimits{Bytes: 1, Inodes: 1, VFSes: 1}) {
		t.Errorf("limits %+v, want 1, 1 and 1", got)
	}

	if n, _ := f.mod.db.countEntries(vol.ID); n != 3 {
		t.Errorf("entries %d, want 3", n)
	}
	if u, _ := f.mod.db.countContent(vol.ID); u != 16 {
		t.Errorf("usage %d, want 16", u)
	}

	c := manageOpen(t, f.mod.OpVolumes, f.user, "vfs.volumes", "")
	info := manageExpect[*vfsapi.Info](t, c)
	if info.Quota != 1 || info.InodeLimit != 1 || info.VFSLimit != 1 || info.Usage != 16 || info.Inodes != 3 ||
		info.VFSCount != 1 {
		t.Errorf("info %+v, want quota 1, inode limit 1, VFS limit 1, usage 16, inodes 3, one VFS", *info)
	}
}

// TestSetQuotaNeedsNoVFS: the limits belong to the identity, so an identity without a VFS takes them.
func TestSetQuotaNeedsNoVFS(t *testing.T) {
	f := newManageFixture(t)
	id := astral.GenerateIdentity()

	manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpSetQuota, f.user, "vfs.set_quota?vfs="+id.String()+"&bytes=1", ""))

	if got := limitsOf(t, f.mod, id); got.Bytes != 1 {
		t.Errorf("byte limit %d, want 1", got.Bytes)
	}
	if _, err := f.mod.db.findVolume(id, defaultName); !errors.Is(err, vfsapi.ErrNoSuchVFS) {
		t.Errorf("vfs.set_quota made a VFS: %v", err)
	}
}

// A caller without the manage action is refused, whether the identity holds a VFS or not.
func TestSetQuotaRefusesAStranger(t *testing.T) {
	f := newManageFixture(t)
	existing := astral.GenerateIdentity()
	createVFS(t, f.mod, existing)

	for _, id := range []*astral.Identity{existing, astral.GenerateIdentity()} {
		c := manageOpen(t, f.mod.OpSetQuota, astral.GenerateIdentity(), "vfs.set_quota?vfs="+id.String()+"&bytes=1", "")
		manageExpectError(t, c, vfsapi.ErrNotPermitted)
	}
}

// TestSetQuotaLeavesOtherIdentitiesUnchanged: vfs.set_quota on one identity leaves the limits of another as they
// were.
func TestSetQuotaLeavesOtherIdentitiesUnchanged(t *testing.T) {
	f := newManageFixture(t)
	id := astral.GenerateIdentity()
	createVFS(t, f.mod, id)
	manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpSetQuota, f.user, "vfs.set_quota?vfs="+id.String()+"&bytes=100&inodes=7", ""))

	manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpSetQuota, f.user, "vfs.set_quota?vfs="+astral.GenerateIdentity().String()+"&bytes=1&inodes=1&vfses=1", ""))

	if got := limitsOf(t, f.mod, id); got != (identityLimits{Bytes: 100, Inodes: 7, VFSes: defaultVFSLimit}) {
		t.Errorf("limits %+v, want 100, 7 and the config's VFS limit", got)
	}
}
