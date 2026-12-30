package user

import (
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// oldFolderRig is a store over a fakeVFS whose default VFS holds a set in the old
// folder.
type oldFolderRig struct {
	t     *testing.T
	ctx   *astral.Context
	vfs   *fakeVFS
	files *carriedSwarmFiles
	store *swarmstate.Store
}

func newOldFolderRig(t *testing.T) *oldFolderRig {
	t.Helper()
	r := &oldFolderRig{t: t, ctx: astral.NewContext(nil), vfs: newFakeVFS(t, 100)}
	r.restart()
	return r
}

// restart starts anew with the files as they are.
func (r *oldFolderRig) restart() {
	kinds := swarmstate.UserKinds()
	files := setFiles(r.vfs, kinds.Names()...)
	old := files
	old.vfs, old.dir = "default", oldSwarmStateDir
	r.files = &carriedSwarmFiles{swarmFiles: files, old: old, has: func(id *astral.ObjectID) bool { return r.store.Has(id) }}
	accept := func(swarmstate.View, astral.Object) swarmstate.Verdict { return swarmstate.Accept }
	r.store = swarmstate.New(r.files, kinds, func(astral.Object) error { return nil }, accept)
}

// putOld writes a ban to the old folder and returns its ID and file name.
func (r *oldFolderRig) putOld() (*astral.ObjectID, string) {
	r.t.Helper()
	ban := sampleSignedValid(astral.GenerateIdentity(), astral.GenerateIdentity())
	id := mustID(r.t, ban)
	data, err := astral.EncodeBytes(ban, astral.Canonical())
	if err != nil {
		r.t.Fatal(err)
	}
	name := swarmstate.Name(*id, ban)
	r.vfs.files.Set("default:"+oldSwarmStateDir+"/"+name, data)
	return id, name
}

// requireCopies requires the VFS of the set to hold the files named want, no
// others.
func (r *oldFolderRig) requireCopies(want ...string) {
	r.t.Helper()
	got, err := r.files.swarmFiles.List(r.ctx)
	slices.Sort(got)
	slices.Sort(want)
	if err != nil || !slices.Equal(got, want) {
		r.t.Fatalf("the vfs of the set holds %v, %v; want %v", got, err, want)
	}
}

func (r *oldFolderRig) load() {
	r.t.Helper()
	if err := r.store.Load(r.ctx); err != nil {
		r.t.Fatalf("Load: %v", err)
	}
}

func (r *oldFolderRig) rescan() {
	r.t.Helper()
	if err := r.store.Rescan(r.ctx); err != nil {
		r.t.Fatalf("Rescan: %v", err)
	}
}

// TestOldEntriesLoadThenGetTheirFiles: a load holds the old entries, the rescan
// writes their files, and a file that is no entry is left out. The old files
// stay, and are not listed once every one has its copy.
func TestOldEntriesLoadThenGetTheirFiles(t *testing.T) {
	r := newOldFolderRig(t)
	id1, name1 := r.putOld()
	id2, name2 := r.putOld()
	r.vfs.files.Set("default:/swarmstate/"+(&user.SignedExpulsion{}).ObjectType()+"/note", []byte("note"))
	r.load()
	if !r.store.Has(id1) || !r.store.Has(id2) {
		t.Fatal("the loaded set lacks an old entry")
	}

	r.rescan()
	r.requireCopies(name1, name2)
	if n := r.vfs.files.Len(); n != 5 {
		t.Errorf("the node holds %v files; want the 3 old files and 2 copies", n)
	}

	r.rescan()
	late, _ := r.putOld()
	r.rescan()
	if r.store.Has(late) {
		t.Error("the old folder is still read after every entry has its copy")
	}
	r.restart()
	r.load()
	if !r.store.Has(late) {
		t.Error("the next start lacks the entry added to the old folder since")
	}
}

// TestOldEntryUnreadableAtTheStartIsHeldOnceReadable: the start goes on without
// it, and each rescan fails, so its caller runs it again, until the file reads.
func TestOldEntryUnreadableAtTheStartIsHeldOnceReadable(t *testing.T) {
	r := newOldFolderRig(t)
	id, name := r.putOld()
	r.vfs.unreadable = true
	r.load()
	if err := r.store.Rescan(r.ctx); err == nil || r.store.Has(id) {
		t.Fatalf("Rescan with an unreadable old file = %v; want an error", err)
	}

	r.vfs.unreadable = false
	r.rescan()
	if !r.store.Has(id) {
		t.Fatal("the set lacks the entry once its old file can be read")
	}
	r.rescan()
	r.requireCopies(name)
}

// TestOldEntriesLoadWithoutRoomForTheirFiles: a node with no room for the copies,
// or for the VFS itself, holds the old entries, and gets the files once there is
// room, also after a start that was cut off between two copies.
func TestOldEntriesLoadWithoutRoomForTheirFiles(t *testing.T) {
	r := newOldFolderRig(t)
	id1, name1 := r.putOld()
	id2, name2 := r.putOld()
	r.vfs.noRoomFor, r.vfs.maxFiles = user.SwarmStateVFS, 3
	for _, step := range []string{"no room for the vfs", "room for one copy"} {
		r.restart()
		r.load()
		if !r.store.Has(id1) || !r.store.Has(id2) {
			t.Fatalf("%v: the loaded set lacks an old entry", step)
		}
		if err := r.store.Rescan(r.ctx); err == nil {
			t.Fatalf("%v: Rescan reports no error, so nothing runs it again", step)
		}
		r.vfs.noRoomFor = ""
	}

	r.vfs.maxFiles = 100
	r.restart()
	r.load()
	r.rescan()
	r.requireCopies(name1, name2)
}
