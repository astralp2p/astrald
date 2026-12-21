package vfs

import (
	"errors"
	"slices"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// The tests of named VFSes: the acceptance criteria of the ticket "VFS: add named VFSes (every op takes a name)".

// namedFixture is a module with a repository in memory and one identity that holds the VFSes "a" and "b".
type namedFixture struct {
	mod  *Module
	id   *astral.Identity
	a, b *dbVolume
}

func newNamedFixture(t *testing.T) *namedFixture {
	t.Helper()

	mod, _, _ := changeTestModule(t)
	id := astral.GenerateIdentity()

	return &namedFixture{mod: mod, id: id, a: createNamedVFS(t, mod, id, "a"), b: createNamedVFS(t, mod, id, "b")}
}

// open returns the VFS of the fixture's identity named name, as the identity uses it.
func (f *namedFixture) open(name string) vfsapi.VFS { return f.mod.Open(f.id, f.id, name) }

// writeFile writes content at path through the Go API and returns the error of the write or the commit.
func writeFile(v vfsapi.VFS, path, content string) error {
	w, err := v.Write(testContext(), path)
	if err != nil {
		return err
	}
	defer w.Discard()

	if _, err = w.Write([]byte(content)); err != nil {
		return err
	}
	_, err = w.Commit()

	return err
}

// mustWrite is writeFile that fails the test on an error.
func mustWrite(t *testing.T, v vfsapi.VFS, path, content string) {
	t.Helper()

	if err := writeFile(v, path, content); err != nil {
		t.Fatalf("write %v: %v", path, err)
	}
}

// names returns the names of the entries of the folder at path.
func names(t *testing.T, v vfsapi.VFS, path string) (got []string) {
	t.Helper()

	entries, err := v.Ls(testContext(), path)
	if err != nil {
		t.Fatalf("ls %v: %v", path, err)
	}
	for _, e := range entries {
		got = append(got, string(e.Name))
	}

	return got
}

// infoOf returns the facts of a VFS as vfs.statfs answers them.
func infoOf(t *testing.T, mod *Module, vol *dbVolume) *vfsapi.Info {
	t.Helper()

	info, err := mod.vfsInfo(vol)
	if err != nil {
		t.Fatalf("info of %v: %v", vol.Name, err)
	}

	return info
}

// TestNamedVFSesOfOneIdentityAreSeparate: criterion 1. Two VFSes of one identity keep their own entries, usage,
// inodes, limits, evaluator and root ObjectID.
func TestNamedVFSesOfOneIdentityAreSeparate(t *testing.T) {
	f := newNamedFixture(t)
	a, b := f.open("a"), f.open("b")

	mustWrite(t, a, "/x", "hello")
	if err := a.Mkdir(testContext(), "/dir"); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	mustWrite(t, b, "/y", "abc")

	if got := names(t, a, "/"); !slices.Equal(got, []string{"dir", "x"}) {
		t.Errorf("entries of a = %v, want dir and x", got)
	}
	if got := names(t, b, "/"); !slices.Equal(got, []string{"y"}) {
		t.Errorf("entries of b = %v, want y", got)
	}
	if _, err := a.Stat(testContext(), "/y"); !errors.Is(err, vfsapi.ErrNotFound) {
		t.Errorf("stat of b's file in a: %v, want not found", err)
	}

	infoA, infoB := infoOf(t, f.mod, f.a), infoOf(t, f.mod, f.b)
	if infoA.Name != "a" || infoA.Usage != 5 || infoA.Inodes != 2 {
		t.Errorf("info of a = name %q, usage %v, inodes %v; want a, 5, 2", infoA.Name, infoA.Usage, infoA.Inodes)
	}
	if infoB.Name != "b" || infoB.Usage != 3 || infoB.Inodes != 1 {
		t.Errorf("info of b = name %q, usage %v, inodes %v; want b, 3, 1", infoB.Name, infoB.Usage, infoB.Inodes)
	}
	if infoA.Root == infoB.Root {
		t.Errorf("both VFSes have the root %v", infoA.Root)
	}

	if err := f.mod.setLimits(f.id, "a", 100, 10); err != nil {
		t.Fatalf("setLimits: %v", err)
	}
	endpoint := "astral://" + f.id.String() + ":" + vfsapi.MethodAuthorize
	if err := f.mod.SetEvaluator(f.id, "a", endpoint); err != nil {
		t.Fatalf("SetEvaluator: %v", err)
	}

	infoA, infoB = infoOf(t, f.mod, f.a), infoOf(t, f.mod, f.b)
	if infoA.Quota != 100 || infoA.InodeLimit != 10 || string(infoA.Evaluator) != endpoint {
		t.Errorf("a = quota %v, inode limit %v, evaluator %q; want 100, 10, %q", infoA.Quota, infoA.InodeLimit,
			infoA.Evaluator, endpoint)
	}
	if infoB.Quota != astral.Uint64(defaultByteLimit) || infoB.InodeLimit != astral.Uint64(defaultInodeLimit) ||
		infoB.Evaluator != "" {
		t.Errorf("b changed with a: quota %v, inode limit %v, evaluator %q", infoB.Quota, infoB.InodeLimit,
			infoB.Evaluator)
	}

	if err := b.Remove(testContext(), "/y", false); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if got := names(t, a, "/"); !slices.Equal(got, []string{"dir", "x"}) {
		t.Errorf("a remove in b changed a: %v", got)
	}
	if got := infoOf(t, f.mod, f.a).Root; got != infoA.Root {
		t.Errorf("a remove in b moved the root of a from %v to %v", infoA.Root, got)
	}
}

// TestEveryOpAnswersTheErrorsOfAName: criterion 2. Each op that takes a VFS answers no such vfs for an unknown
// name and invalid name for an empty or a broken one; the read checks the name through the Go API, since the op
// answers a refusal alone.
func TestEveryOpAnswersTheErrorsOfAName(t *testing.T) {
	f := newNamedFixture(t)
	mustWrite(t, f.open("a"), "/f", "x")

	fileOps := map[string]struct {
		fn   any
		args map[string]any
	}{
		"ls":     {f.mod.OpLs, map[string]any{}},
		"stat":   {f.mod.OpStat, map[string]any{"path": "/f"}},
		"statfs": {f.mod.OpStatfs, map[string]any{}},
		"write":  {f.mod.OpWrite, map[string]any{"path": "/g"}},
		"mkdir":  {f.mod.OpMkdir, map[string]any{"path": "/d"}},
		"move":   {f.mod.OpMove, map[string]any{"from": "/f", "to": "/g"}},
		"remove": {f.mod.OpRemove, map[string]any{"path": "/f"}},
		"touch":  {f.mod.OpTouch, map[string]any{"path": "/f"}},
		"chtimes": {f.mod.OpChtimes, map[string]any{"path": "/f",
			"time": time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC).Format(time.RFC3339Nano)}},
	}
	manageOps := map[string]struct {
		fn   any
		args map[string]any
	}{
		"set_quota":     {f.mod.OpSetQuota, map[string]any{"bytes": 1, "inodes": 1}},
		"set_evaluator": {f.mod.OpSetEvaluator, map[string]any{"endpoint": ""}},
	}

	for _, tc := range []struct {
		name string
		want error
	}{
		{"nope", vfsapi.ErrNoSuchVFS},
		{"", vfsapi.ErrInvalidName},
		{"a/b", vfsapi.ErrInvalidName},
		{"..", vfsapi.ErrInvalidName},
	} {
		for op, o := range fileOps {
			t.Run(op+" "+tc.name, func(t *testing.T) {
				args := map[string]any{"vfs": f.id.String(), "name": tc.name}
				for k, v := range o.args {
					args[k] = v
				}
				changeTestErr(t, changeTestRoute(t, o.fn, f.id, args).receive(), tc.want)
			})
		}
		for op, o := range manageOps {
			t.Run(op+" "+tc.name, func(t *testing.T) {
				args := map[string]any{"vfs": f.id.String(), "name": tc.name}
				for k, v := range o.args {
					args[k] = v
				}
				changeTestErr(t, changeTestRoute(t, o.fn, f.mod.identity, args).receive(), tc.want)
			})
		}

		ctx := testContext()
		if _, err := f.mod.vfsOf(f.id, f.id, tc.name).Read(ctx, "/f", 0, 0); !errors.Is(err, tc.want) {
			t.Errorf("read %q: %v, want %v", tc.name, err, tc.want)
		}
	}

	// note: vfs.create makes an unknown name, and refuses a broken one.
	for _, name := range []string{"", "a/b"} {
		args := map[string]any{"vfs": f.id.String(), "name": name}
		changeTestErr(t, changeTestRoute(t, f.mod.OpCreate, f.mod.identity, args).receive(), vfsapi.ErrInvalidName)
	}
}

// TestChtimesActsOnTheNamedVFS: vfs.chtimes with a name sets the time of the entry in that VFS alone.
func TestChtimesActsOnTheNamedVFS(t *testing.T) {
	f := newNamedFixture(t)
	mustWrite(t, f.open("a"), "/f", "x")
	mustWrite(t, f.open("b"), "/f", "x")
	before := changeTestMustFind(t, f.mod, f.a, "/f").ModTime

	when := time.Date(2030, 1, 2, 3, 4, 5, 6, time.UTC)
	args := map[string]any{"path": "/f", "time": when.Format(time.RFC3339Nano)}
	changeTestEntry(t, changeTestCall(t, f.mod.OpChtimes, f.b, args))

	if got := changeTestMustFind(t, f.mod, f.b, "/f").ModTime; got != when.UnixNano() {
		t.Errorf("time of b's file = %d, want %d", got, when.UnixNano())
	}
	if got := changeTestMustFind(t, f.mod, f.a, "/f").ModTime; got != before {
		t.Errorf("chtimes of b changed a's file from %d to %d", before, got)
	}
}

// TestNameIsCheckedAfterTheAccess: a caller without access learns nothing about a name.
func TestNameIsCheckedAfterTheAccess(t *testing.T) {
	f := newNamedFixture(t)
	stranger := astral.GenerateIdentity()

	for _, name := range []string{"", "a/b", "nope", "a"} {
		args := map[string]any{"vfs": f.id.String(), "name": name}
		changeTestErr(t, changeTestRoute(t, f.mod.OpLs, stranger, args).receive(), vfsapi.ErrNotPermitted)
	}
}

// TestCallWithoutANameActsOnTheDefaultVFS: criterion 3. A call without a name reads and changes the VFS named
// default, and the manage ops act on it.
func TestCallWithoutANameActsOnTheDefaultVFS(t *testing.T) {
	f := newNamedFixture(t)
	def := createVFS(t, f.mod, f.id)

	changeTestEntry(t, changeTestWrite(t, f.mod, def, "/f", "data"))
	if changeTestFind(t, f.mod, def, "/f") == nil {
		t.Fatal("a write without a name did not reach the default VFS")
	}
	for _, vol := range []*dbVolume{f.a, f.b} {
		if changeTestFind(t, f.mod, vol, "/f") != nil {
			t.Fatalf("a write without a name reached %q", vol.Name)
		}
	}

	ls := changeTestRoute(t, f.mod.OpLs, f.id, map[string]any{"vfs": f.id.String()})
	if e := changeTestEntry(t, ls.receive()); e.Name != "f" {
		t.Fatalf("ls without a name listed %q, want f", e.Name)
	}

	node := f.mod.identity
	quota := map[string]any{"vfs": f.id.String(), "bytes": 7, "inodes": 8}
	changeTestAck(t, changeTestRoute(t, f.mod.OpSetQuota, node, quota).receive())
	if def = reloadVolume(t, f.mod, def); def.byteLimit() != 7 || def.inodeLimit() != 8 {
		t.Fatalf("set_quota without a name set %d and %d on default", def.byteLimit(), def.inodeLimit())
	}

	other := astral.GenerateIdentity()
	changeTestAck(t, changeTestRoute(t, f.mod.OpCreate, node, map[string]any{"vfs": other.String()}).receive())
	if _, err := f.mod.db.findVolume(other, defaultName); err != nil {
		t.Fatalf("create without a name made no default VFS: %v", err)
	}

	// note: the Go API takes an empty name for the default.
	if got := names(t, f.mod.Open(f.id, f.id, ""), "/"); !slices.Equal(got, []string{"f"}) {
		t.Fatalf("Open with an empty name listed %v, want f", got)
	}
}

// reloadVolume returns a VFS as stored.
func reloadVolume(t *testing.T, mod *Module, vol *dbVolume) *dbVolume {
	t.Helper()

	vol, err := mod.db.findVolumeByID(vol.ID)
	if err != nil {
		t.Fatalf("find volume: %v", err)
	}

	return vol
}

// TestCreateVFSNames: the Go API creates each name once, takes an empty name for the default and refuses a broken
// one.
func TestCreateVFSNames(t *testing.T) {
	mod := testModule(t)
	id := astral.GenerateIdentity()

	for _, name := range []string{"a", "b", "a", "", defaultName} {
		if err := mod.CreateVFS(id, name); err != nil {
			t.Fatalf("CreateVFS %q: %v", name, err)
		}
	}
	for _, name := range []string{".", "..", "a/b", "a\x00b", string([]byte{0xff})} {
		if err := mod.CreateVFS(id, name); !errors.Is(err, vfsapi.ErrInvalidName) {
			t.Fatalf("CreateVFS %q: %v, want invalid name", name, err)
		}
	}

	var got []string
	if err := mod.db.Model(&dbVolume{}).Where("identity = ?", id).Order("name").Pluck("name", &got).Error; err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"a", "b", defaultName}) {
		t.Fatalf("VFSes %v, want a, b and default", got)
	}

	errs := make(chan error, 8)
	for range cap(errs) {
		go func() { errs <- mod.CreateVFS(id, "c") }()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent CreateVFS: %v", err)
		}
	}
	var n int64
	mod.db.Model(&dbVolume{}).Where("identity = ? AND name = ?", id, "c").Count(&n)
	if n != 1 {
		t.Fatalf("%d VFSes named c, want 1", n)
	}
}

// refContract is an unexpired contract from issuer to subject with one clause for action, whose constraints are
// the members.
func refContract(t *testing.T, issuer, subject *astral.Identity, action astral.Object, members ...astral.Object) *authapi.SignedContract {
	t.Helper()

	clause := &authapi.Clause{Type: astral.String8(action.ObjectType()), Constraints: astral.NewBundle()}
	if err := clause.Constraints.Append(members...); err != nil {
		t.Fatalf("append constraints: %v", err)
	}

	sig := &cryptoapi.Signature{Scheme: cryptoapi.SchemeASN1, Data: astral.Bytes16("unchecked")}

	return &authapi.SignedContract{
		Contract: &authapi.Contract{
			Issuer:    issuer,
			Subject:   subject,
			Clauses:   []*authapi.Clause{clause},
			ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
		},
		IssuerSig:  sig,
		SubjectSig: sig,
	}
}

// TestClauseCoversNames: criterion 4, on the real auth module. A clause that lists the identity covers every VFS
// of it; a clause that lists a mod.vfs.ref covers that name only, never another name of the identity.
func TestClauseCoversNames(t *testing.T) {
	mod, authority := authzModule(t)
	ctx := testContext()
	owner, byRef, byID := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	for _, name := range []string{defaultName, "a", "b"} {
		createNamedVFS(t, mod, owner, name)
	}

	authzIndex(t, authority, refContract(t, owner, byRef, &vfsapi.ReadAction{}, &vfsapi.Ref{VFS: owner, Name: "a"}))
	authzIndex(t, authority, refContract(t, owner, byID, &vfsapi.ReadAction{}, owner))

	for _, tc := range []struct {
		holder string
		caller *astral.Identity
		name   string
		want   error
	}{
		{"ref", byRef, "a", nil},
		{"ref", byRef, "b", vfsapi.ErrNotPermitted},
		{"ref", byRef, defaultName, vfsapi.ErrNotPermitted},
		{"identity", byID, "a", nil},
		{"identity", byID, "b", nil},
		{"identity", byID, defaultName, nil},
	} {
		if _, err := mod.vfsOf(tc.caller, owner, tc.name).volume(ctx, accessRead); err != tc.want {
			t.Errorf("read of %q by the %v holder: %v, want %v", tc.name, tc.holder, err, tc.want)
		}
	}

	// note: a read clause grants no write, by name or not.
	if _, err := mod.vfsOf(byRef, owner, "a").volume(ctx, accessWrite); err != vfsapi.ErrNotPermitted {
		t.Errorf("write of a by the ref holder: %v, want not permitted", err)
	}
}

// TestOwnerRoleAndHoldersCoverEveryName: an identity whose only VFS has another name than default holds the owner
// role, and reads the objects that VFS holds.
func TestOwnerRoleAndHoldersCoverEveryName(t *testing.T) {
	mod := testModule(t)
	ctx := testContext()
	app, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	vol := createNamedVFS(t, mod, app, "docs")
	file := addFile(t, mod, vol, vol.RootID, "f", "held")

	role := &vfsapi.OwnerRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(app)}}
	if !mod.hasVFS(ctx, role) {
		t.Fatal("an identity with a VFS named docs lacks the owner role")
	}
	if !mod.holds(app, file.ObjectID) {
		t.Fatal("the content of a VFS named docs is not held for its identity")
	}
	if mod.holds(other, file.ObjectID) {
		t.Fatal("the content of app's VFS is held for another identity")
	}
	if _, err := mod.Open(app, app, "docs").Stat(ctx, "/f"); err != nil {
		t.Fatalf("the owner stats its VFS named docs: %v", err)
	}
}

// TestEachNamedVFSHasItsOwnEvaluator: the evaluator of one name is asked about that name only, and its question
// carries the name.
func TestEachNamedVFSHasItsOwnEvaluator(t *testing.T) {
	f := newEvaluatorFixture(t)
	owner, caller := astral.GenerateIdentity(), astral.GenerateIdentity()
	createNamedVFS(t, f.mod, owner, "a")
	createNamedVFS(t, f.mod, owner, "b")

	endpoint := "astral://" + astral.GenerateIdentity().String() + ":" + vfsapi.MethodAuthorize
	e := &fakeEvaluator{allow: true}
	f.auth.evaluators[endpoint] = e
	if err := f.mod.SetEvaluator(owner, "a", endpoint); err != nil {
		t.Fatalf("SetEvaluator: %v", err)
	}

	ctx := testContext()
	if _, err := f.mod.vfsOf(caller, owner, "a").volume(ctx, accessRead); err != nil {
		t.Fatalf("read of a, which the evaluator allows: %v", err)
	}
	if _, err := f.mod.vfsOf(caller, owner, "b").volume(ctx, accessRead); err != vfsapi.ErrNotPermitted {
		t.Fatalf("read of b, which has no evaluator: %v", err)
	}
	if len(e.asked) != 1 {
		t.Fatalf("the evaluator of a was asked %d times, want once", len(e.asked))
	}
	if got := e.asked[0].(*vfsapi.ReadAction); got.Name != "a" || !got.VFSID.IsEqual(owner) {
		t.Fatalf("the evaluator was asked about %v %q, want %v a", got.VFSID, got.Name, owner)
	}
}

// TestVolumesReportsEveryName: vfs.volumes reports each VFS of an identity with its name.
func TestVolumesReportsEveryName(t *testing.T) {
	f := newManageFixture(t)
	id := astral.GenerateIdentity()
	createNamedVFS(t, f.mod, id, "a")
	createNamedVFS(t, f.mod, id, "b")

	c := manageOpen(t, f.mod.OpVolumes, f.user, "vfs.volumes", "")
	var got []string
	for {
		obj, err := c.next(t)
		if err != nil {
			t.Fatalf("receive: %v", err)
		}
		info, ok := obj.(*vfsapi.Info)
		if !ok {
			break
		}
		if info.VFS.IsEqual(id) {
			got = append(got, string(info.Name))
		}
	}
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("vfs.volumes named %v for the identity, want a and b", got)
	}
}
