package user

import (
	"bytes"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	userapi "github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astral-go/sig"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// fakeVFS is a node that serves vfs.ls, vfs.stat and vfs.write of its VFSes to
// itself only, as the vfs module answers them, over files keyed by the name of
// the VFS and the path. A write
// of a new file past maxFiles is cut off with vfsapi.ErrQuotaExceeded, as the vfs
// module cuts off a stream over the byte limit. Its local repository holds the
// content of its files.
type fakeVFS struct {
	*routing.OpRouter
	id       *astral.Identity
	files    sig.Map[string, []byte]
	maxFiles int
	// noRoomFor names a VFS that does not exist and cannot be created.
	noRoomFor string
	// unreadable makes each read of the local repository fail.
	unreadable bool
	// unmarkedReads counts the reads of the local repository without the
	// housekeeping mark.
	unmarkedReads atomic.Int32
}

type fakeVFSArgs struct {
	Name  string
	Path  string
	Limit uint64
}

// key returns the key of the file or folder the arguments name.
func (a fakeVFSArgs) key() string { return a.Name + ":" + strings.TrimSuffix(a.Path, "/") }

func newFakeVFS(t *testing.T, maxFiles int) *fakeVFS {
	t.Helper()

	f := &fakeVFS{OpRouter: routing.NewOpRouter(), id: astral.GenerateIdentity(), maxFiles: maxFiles}
	ops := map[string]any{vfsapi.MethodLs: f.ls, vfsapi.MethodStat: f.stat, vfsapi.MethodWrite: f.write}
	for name, fn := range ops {
		op, err := routing.NewOp(fn)
		if err != nil {
			t.Fatalf("new op %v: %v", name, err)
		}
		if err = f.AddOp(name, op); err != nil {
			t.Fatalf("add op %v: %v", name, err)
		}
	}
	return f
}

func (f *fakeVFS) Identity() *astral.Identity { return f.id }

func (f *fakeVFS) ls(_ *astral.Context, q *routing.IncomingQuery, args fakeVFSArgs) error {
	if !q.Caller().IsEqual(f.id) {
		return q.Reject()
	}
	ch := q.Accept()
	defer ch.Close()

	if args.Name == f.noRoomFor {
		return ch.Send(astral.Err(vfsapi.ErrNoVFSesLeft))
	}
	entries := map[string]*vfsapi.Entry{}
	for file, data := range f.files.Clone() {
		rest, ok := strings.CutPrefix(file, args.key()+"/")
		if !ok {
			continue
		}
		name, _, nested := strings.Cut(rest, "/")
		entries[name] = &vfsapi.Entry{Name: astral.String8(name)}
		if nested {
			entries[name].Flags = vfsapi.FlagFolder
			continue
		}
		id, err := astral.Resolve(bytes.NewReader(data))
		if err != nil {
			return ch.Send(astral.Err(err))
		}
		entries[name].ID = *id
	}
	if len(entries) == 0 {
		return ch.Send(astral.Err(vfsapi.ErrNotFound))
	}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		if err := ch.Send(entries[name]); err != nil {
			return err
		}
	}
	return ch.Send(&astral.EOS{})
}

func (f *fakeVFS) stat(_ *astral.Context, q *routing.IncomingQuery, args fakeVFSArgs) error {
	data, ok := f.files.Get(args.key())
	if !q.Caller().IsEqual(f.id) {
		return q.Reject()
	}
	ch := q.Accept()
	defer ch.Close()
	switch {
	case args.Name == f.noRoomFor:
		return ch.Send(astral.Err(vfsapi.ErrNoVFSesLeft))
	case !ok:
		return ch.Send(astral.Err(vfsapi.ErrNotFound))
	}

	id, err := astral.Resolve(bytes.NewReader(data))
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(&vfsapi.Entry{Name: astral.String8(path.Base(args.Path)), ID: *id})
}

func (f *fakeVFS) GetRepository(name string) objectsmod.Repository {
	if name != objectsapi.RepoLocal {
		return nil
	}
	return fakeLocal{vfs: f}
}

// fakeLocal is the local repository of a fakeVFS.
type fakeLocal struct {
	objectsmod.Repository
	vfs *fakeVFS
}

func (r fakeLocal) Read(ctx *astral.Context, id *astral.ObjectID, offset, limit int64) (objectsmod.Reader, error) {
	if !objectsmod.IsHousekeeping(ctx) {
		r.vfs.unmarkedReads.Add(1)
	}
	if r.vfs.unreadable {
		return nil, objectsmod.ErrNotFound
	}
	for _, data := range r.vfs.files.Clone() {
		if content, _ := astral.Resolve(bytes.NewReader(data)); *content != *id {
			continue
		}
		data = data[offset:]
		if limit > 0 && int64(len(data)) > limit {
			data = data[:limit]
		}
		return fakeReader{data: bytes.NewReader(data)}, nil
	}
	return nil, objectsmod.ErrNotFound
}

type fakeReader struct {
	objectsmod.Reader
	data *bytes.Reader
}

func (r fakeReader) Read(p []byte) (int, error) { return r.data.Read(p) }
func (fakeReader) Close() error                 { return nil }

func (f *fakeVFS) write(_ *astral.Context, q *routing.IncomingQuery, args fakeVFSArgs) error {
	if !q.Caller().IsEqual(f.id) {
		return q.Reject()
	}
	ch := q.Accept()
	defer ch.Close()
	if err := ch.Send(&astral.Ack{}); err != nil {
		return err
	}

	_, replaced := f.files.Get(args.key())
	full := !replaced && f.files.Len() >= f.maxFiles
	var data []byte
	err := ch.Switch(
		func(b *astral.Blob) error {
			if full {
				return vfsapi.ErrQuotaExceeded
			}
			data = append(data, *b...)
			return nil
		},
		func(*objectsapi.CommitMsg) error { return channel.ErrBreak },
	)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	id, err := astral.Resolve(bytes.NewReader(data))
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	f.files.Replace(args.key(), data)
	return ch.Send(&vfsapi.Entry{Name: astral.String8(path.Base(args.Path)), ID: *id})
}

// setFiles returns the files of the set in vfs, with the kind folders kinds.
func setFiles(vfs *fakeVFS, kinds ...string) swarmFiles {
	return swarmFiles{node: vfs, repos: vfs, vfs: userapi.SwarmStateVFS, kinds: kinds}
}

func TestFilesWriteReturnsContentID(t *testing.T) {
	vfs := newFakeVFS(t, 10)
	files := setFiles(vfs)
	ctx := astral.NewContext(nil)
	data := []byte("an entry")

	id, err := files.Write(ctx, "name", data)
	if err != nil {
		t.Fatal(err)
	}
	want, err := astral.Resolve(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if *id != *want {
		t.Errorf("Write = %v, want %v", id, want)
	}
	if stored, _ := vfs.files.Get("swarmstate:/name"); !bytes.Equal(stored, data) {
		t.Errorf("swarmstate:/name holds %q, want %q", stored, data)
	}
	if read, err := files.Read(ctx, "name"); err != nil || !bytes.Equal(read, data) {
		t.Errorf("Read = %q, %v; want %q", read, err, data)
	}
}

// TestFilesListReadsKindFolders: List names the files of the folders of the
// known kinds only; a file at the root, in a folder of no kind, deeper than a
// kind folder, or in another VFS is not listed.
func TestFilesListReadsKindFolders(t *testing.T) {
	vfs := newFakeVFS(t, 10)
	kinds := swarmstate.UserKinds().Names()
	files := setFiles(vfs, kinds...)
	ctx := astral.NewContext(nil)

	names, err := files.List(ctx)
	if err != nil || len(names) != 0 {
		t.Fatalf("List of a VFS with no folder = %v, %v; want none", names, err)
	}

	k1, k2 := kinds[0], kinds[1]
	for _, file := range []string{
		"swarmstate:/flat", "swarmstate:/" + k2 + "/b", "swarmstate:/" + k1 + "/a",
		"swarmstate:/" + k1 + "/sub/c", "swarmstate:/no.such_kind/e", "default:/" + k1 + "/d",
	} {
		vfs.files.Set(file, []byte(file))
	}
	names, err = files.List(ctx)
	slices.Sort(names)
	want := []string{k1 + "/a", k2 + "/b"}
	slices.Sort(want)
	if err != nil || !slices.Equal(names, want) {
		t.Errorf("List = %v, %v; want %v", names, err, want)
	}
}

func TestFilesReadStopsPastMaxEntrySize(t *testing.T) {
	vfs := newFakeVFS(t, 10)
	vfs.files.Set("swarmstate:/big", make([]byte, 2*swarmstate.MaxEntrySize))

	data, err := setFiles(vfs).Read(astral.NewContext(nil), "big")
	if err != nil || len(data) != swarmstate.MaxEntrySize+1 {
		t.Errorf("Read = %v bytes, %v; want %v bytes", len(data), err, swarmstate.MaxEntrySize+1)
	}
}

// why: the store reads every entry at each start, which must leave the read
// times of the content unchanged.
func TestFilesReadIsHousekeeping(t *testing.T) {
	vfs := newFakeVFS(t, 10)
	vfs.files.Set("swarmstate:/name", []byte("an entry"))

	data, err := setFiles(vfs).Read(astral.NewContext(nil), "name")
	if err != nil || string(data) != "an entry" {
		t.Fatalf("Read = %q, %v; want %q", data, err, "an entry")
	}
	if n := vfs.unmarkedReads.Load(); n != 0 {
		t.Errorf("read the content %v times without the housekeeping mark, want 0", n)
	}
}

// why a store over the adapter: the refusal must reach Add as ErrFull, the
// error the puller backs off on.
func TestFilesQuotaRefusalIsErrFull(t *testing.T) {
	vfs := newFakeVFS(t, 2)
	// note: the entries are strings, so the table holds their kind.
	kinds := swarmstate.Kinds{Requests: map[string]swarmstate.RequestKind{astral.String8("").ObjectType(): {}}}
	store := swarmstate.New(setFiles(vfs), kinds,
		func(astral.Object) error { return nil },
		func(swarmstate.View, astral.Object) swarmstate.Verdict { return swarmstate.Accept })
	ctx := astral.NewContext(nil)

	for i, s := range []string{"one", "two", "three"} {
		entry := astral.String8(s)
		added := make(chan error, 1)
		go func() {
			_, err := store.Add(ctx, &entry)
			added <- err
		}()

		var err error
		select {
		case err = <-added:
		case <-time.After(5 * time.Second):
			t.Fatalf("Add %v did not return", s)
		}
		if i < 2 && err != nil {
			t.Fatalf("Add %v: %v", s, err)
		}
		if i == 2 && (!errors.Is(err, swarmstate.ErrFull) || !errors.Is(err, vfsapi.ErrQuotaExceeded)) {
			t.Errorf("Add %v = %v, want %v and %v", s, err, swarmstate.ErrFull, vfsapi.ErrQuotaExceeded)
		}
	}
	if store.Head() != 2 || vfs.files.Len() != 2 {
		t.Errorf("head %v, files %v; want 2, 2", store.Head(), vfs.files.Len())
	}
}

// inProcessRigs names the module-list constant of each rig that runs whole nodes
// in one process, by the file that holds it, relative to this package.
var inProcessRigs = map[string]string{
	"../../../core/nodetest/node.go":        "modules",
	"listen_ports_node_test.go":             "listenPortsModules",
	"../../vfs/src/acceptance_node_test.go": "acceptanceModules",
}

// why: the user module requires vfs, and a node that loads user without it
// stops at load.
func TestEveryInProcessRigThatLoadsUserLoadsVfs(t *testing.T) {
	for file, name := range inProcessRigs {
		list := strings.NewReplacer(",", " ", "[", " ", "]", " ").Replace(readStringConst(t, file, name))
		modules := strings.Fields(list)
		if slices.Contains(modules, "user") && !slices.Contains(modules, "vfs") {
			t.Errorf("%v: %v loads user without vfs", file, name)
		}
	}
}

// readStringConst returns the value of the constant name declared in a Go file
// as string literals joined by +.
func readStringConst(t *testing.T, file, name string) string {
	t.Helper()

	f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatalf("parse %v: %v", file, err)
	}

	var value strings.Builder
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || len(spec.Names) != 1 || spec.Names[0].Name != name || len(spec.Values) != 1 {
			return !found
		}
		found = true
		ast.Inspect(spec.Values[0], func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatalf("%v in %v: %v", name, file, err)
				}
				value.WriteString(s)
			}
			return true
		})
		return false
	})
	if !found {
		t.Fatalf("no constant %v in %v", name, file)
	}
	return value.String()
}
