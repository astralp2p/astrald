package user

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	userapi "github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
	vfsmod "github.com/astralp2p/astrald/mod/vfs"
)

// createdVFSes is a vfs module that records the VFSes it creates, or fails with
// err.
type createdVFSes struct {
	vfsmod.Module
	names []string
	err   error
}

func (m *createdVFSes) CreateVFS(_ *astral.Identity, name string) error {
	if m.err == nil {
		m.names = append(m.names, name)
	}
	return m.err
}

// oldFolderRig is a module over the VFSes of a fakeVFS, whose default VFS may hold a
// set in the old folder.
type oldFolderRig struct {
	t    *testing.T
	mod  *Module
	vfs  *fakeVFS
	made *createdVFSes
	kind string
}

func newOldFolderRig(t *testing.T) *oldFolderRig {
	t.Helper()
	r := &oldFolderRig{t: t, vfs: newFakeVFS(t, 100), made: &createdVFSes{}, kind: swarmstate.UserKinds().Names()[0]}
	r.mod = &Module{node: r.vfs, log: log.New(nil), Deps: Deps{Objects: localObjects{vfs: r.vfs}, VFS: r.made}}
	r.mod.kinds = r.mod.newSwarmKinds(nil)
	return r
}

// localObjects is an objects module with the local repository of vfs only.
type localObjects struct {
	objectsmod.Module
	vfs *fakeVFS
}

func (o localObjects) GetRepository(name string) objectsmod.Repository {
	return o.vfs.GetRepository(name)
}

// put writes content to the old folder under its ID, and returns its name.
func (r *oldFolderRig) put(content []byte) string {
	r.t.Helper()
	id, err := astral.Resolve(bytes.NewReader(content))
	if err != nil {
		r.t.Fatal(err)
	}
	name := r.kind + "/" + id.String()
	r.vfs.files.Set("default:/swarmstate/"+name, content)
	return name
}

// requireSet requires the VFS of the set to hold the files named want and no
// others.
func (r *oldFolderRig) requireSet(want ...string) {
	r.t.Helper()
	got, err := r.mod.newSwarmFiles().List(astral.NewContext(nil))
	slices.Sort(got)
	slices.Sort(want)
	if err != nil || !slices.Equal(got, want) {
		r.t.Fatalf("the vfs of the set holds %v, %v; want %v", got, err, want)
	}
}

// TestCarryOverCopiesTheOldFolder: the first start creates the VFS of the set
// and copies each entry file; the old files stay, and a second start writes
// nothing.
func TestCarryOverCopiesTheOldFolder(t *testing.T) {
	r := newOldFolderRig(t)
	want := []string{r.put([]byte("one")), r.put([]byte("two"))}
	for range 2 {
		if err := r.mod.carryOverSwarmFiles(astral.NewContext(nil)); err != nil {
			t.Fatal(err)
		}
		r.requireSet(want...)
		if n := r.vfs.files.Len(); n != 4 {
			t.Fatalf("the node holds %v files; want the 2 old and the 2 new ones", n)
		}
	}
	if !slices.Equal(r.made.names, []string{userapi.SwarmStateVFS, userapi.SwarmStateVFS}) {
		t.Errorf("created %v; want %v at each start", r.made.names, userapi.SwarmStateVFS)
	}
}

// TestCarryOverLeavesOutWhatIsNoEntry: a file whose name is not the ID of its
// content and a file longer than any entry are not copied, and stop nothing.
func TestCarryOverLeavesOutWhatIsNoEntry(t *testing.T) {
	r := newOldFolderRig(t)
	r.put(make([]byte, swarmstate.MaxEntrySize+1))
	want := r.put([]byte("entry"))
	r.vfs.files.Set("default:/swarmstate/"+r.kind+"/note", []byte("note"))
	r.vfs.files.Set("default:/swarmstate/flat", []byte("flat"))

	if err := r.mod.carryOverSwarmFiles(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	r.requireSet(want)
}

// TestCarryOverGoesOnAfterAFailure: a copy that runs out of room fails, and the
// next one copies the rest.
func TestCarryOverGoesOnAfterAFailure(t *testing.T) {
	r := newOldFolderRig(t)
	want := []string{r.put([]byte("one")), r.put([]byte("two")), r.put([]byte("three"))}
	r.vfs.maxFiles = 4 // the 3 old files and 1 copy

	if err := r.mod.carryOverSwarmFiles(astral.NewContext(nil)); !errors.Is(err, swarmstate.ErrFull) {
		t.Fatalf("a copy without room = %v; want %v", err, swarmstate.ErrFull)
	}
	if n := r.vfs.files.Len(); n != 4 {
		t.Fatalf("the node holds %v files; want 1 copy", n)
	}

	r.vfs.maxFiles = 100
	if err := r.mod.carryOverSwarmFiles(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	r.requireSet(want...)
}

// TestFailedCarryOverIsRetriedBeforeTheLoad: a start whose VFS cannot be created
// waits and tries again, and until then every peer reads as banned.
func TestFailedCarryOverIsRetriedBeforeTheLoad(t *testing.T) {
	f := newStoreFixture(t, true)
	clock := newStepClock()
	f.mod.after = clock.after
	f.mod.bans.Store(nil)
	banned, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	failed := false
	f.mod.prepareSwarmFiles = func(*astral.Context) error {
		if !failed {
			failed = true
			return vfsapi.ErrNoVFSesLeft
		}
		f.files.put(t, sampleSignedValid(f.userID, banned))
		return nil
	}

	loaded := make(chan struct{})
	go func() {
		defer close(loaded)
		f.mod.loadSwarmState()
	}()
	if d := clock.wait(t); d != swarmRetryFirst {
		t.Fatalf("waited %v before the retry; want %v", d, swarmRetryFirst)
	}
	if !f.mod.isBanned(other) {
		t.Error("before the retry: want every peer banned, as the bans are unknown")
	}

	clock.step(t)
	requireDone(t, loaded)
	if !f.mod.isBanned(banned) || f.mod.isBanned(other) {
		t.Error("after the retry: want the carried ban held, and it alone")
	}
}
