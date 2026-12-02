package vfs

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// note: the tests of the failure branches of the directory store, the background compute and the sweeper run on
// the fake clock.

// dirErrorsObjects is the test objects module whose DeleteUnheld returns a set error.
type dirErrorsObjects struct {
	*dirTestObjects
	deleteErr error
}

func (o *dirErrorsObjects) DeleteUnheld(*astral.Context, objectsmod.Repository, *astral.ObjectID, time.Time) error {
	return o.deleteErr
}

// dirErrorsUseDeleteErr makes DeleteUnheld of a test module return err, and returns the test repository.
func dirErrorsUseDeleteErr(t *testing.T, mod *Module, err error) *dirTestRepo {
	t.Helper()

	repo := dirRepo(t, mod)
	objects, ok := mod.Objects.(*dirTestObjects)
	if !ok {
		t.Fatalf("objects = %T, want the test objects", mod.Objects)
	}
	mod.Objects = &dirErrorsObjects{dirTestObjects: objects, deleteErr: err}

	return repo
}

// dirErrorsClaimedNote notes an ObjectID as replaced at notedAt, claims the note as the sweeper does, and returns
// it.
func dirErrorsClaimedNote(t *testing.T, mod *Module, id astral.ObjectID, notedAt int64) dbReplacedDirectory {
	t.Helper()

	if err := mod.db.noteReplaced([]astral.ObjectID{id}, notedAt); err != nil {
		t.Fatalf("note: %v", err)
	}
	notes, err := mod.db.listReplacedBefore(math.MaxInt64, 0, sweepPage)
	if err != nil || len(notes) != 1 {
		t.Fatalf("list notes = %d, %v; want 1", len(notes), err)
	}
	claimed, err := mod.db.claimReplaced(notes[0])
	if err != nil || !claimed {
		t.Fatalf("claim = %v, %v; want claimed", claimed, err)
	}

	return notes[0]
}

// dirErrorsNotes returns the notes of an ObjectID.
func dirErrorsNotes(t *testing.T, mod *Module, id astral.ObjectID) (notes []dbReplacedDirectory) {
	t.Helper()

	if err := mod.db.Where("object_id = ?", &id).Find(&notes).Error; err != nil {
		t.Fatalf("find notes: %v", err)
	}

	return notes
}

// dirErrorsPending returns a copy of the pending entry of a VFS, and whether it is pending.
func dirErrorsPending(mod *Module, id *astral.Identity) (pendingVFS, bool) {
	mod.sched.mu.Lock()
	defer mod.sched.mu.Unlock()

	p := mod.sched.pending[id.String()]
	if p == nil {
		return pendingVFS{}, false
	}

	return *p, true
}

// dirErrorsDue returns the due snapshot of a VFS at now, and whether it is due.
func dirErrorsDue(mod *Module, id *astral.Identity, now time.Time) (dueVFS, bool) {
	ready, _ := mod.sched.dueList(now)
	for _, d := range ready {
		if d.Key == id.String() {
			return d, true
		}
	}

	return dueVFS{}, false
}

// dirErrorsMustDue returns the due snapshot of a VFS at now and fails the test when it is not due.
func dirErrorsMustDue(t *testing.T, mod *Module, id *astral.Identity, now time.Time) dueVFS {
	t.Helper()

	d, ok := dirErrorsDue(mod, id, now)
	if !ok {
		t.Fatalf("%v is not due at %v", id, now)
	}

	return d
}

// dirErrorsLog records the text of every entry a logger emits.
type dirErrorsLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *dirErrorsLog) LogEntry(e *log.Entry) {
	var b strings.Builder
	for _, obj := range e.Objects {
		b.WriteString(astral.Stringify(obj))
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.lines = append(l.lines, b.String())
}

// has reports whether a recorded line contains text.
func (l *dirErrorsLog) has(text string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	for _, line := range l.lines {
		if strings.Contains(line, text) {
			return true
		}
	}

	return false
}

// dirErrorsCaptureLog records the entries the logger of a module emits until the test ends.
func dirErrorsCaptureLog(t *testing.T, mod *Module) *dirErrorsLog {
	t.Helper()

	l := &dirErrorsLog{}
	mod.log.AddLogger(l)
	t.Cleanup(func() { mod.log.RemoveLogger(l) })

	return l
}

func TestStoreDirectoryWithoutRepositoryFails(t *testing.T) {
	mod := testModule(t)

	err := mod.storeDirectory(nil, &plannedDir{Bytes: []byte("abc"), ID: contentID("abc")})
	if !errors.Is(err, errNoWriteRepository) {
		t.Fatalf("store = %v, want %v", err, errNoWriteRepository)
	}
}

func TestStoreDirectoryReturnsCreateError(t *testing.T) {
	mod := testModule(t)
	repo := newChangeTestRepo()
	createErr := errors.New("x")
	repo.createErr = createErr

	err := mod.storeDirectory(repo, &plannedDir{Bytes: []byte("abc"), ID: contentID("abc")})
	if !errors.Is(err, createErr) {
		t.Fatalf("store = %v, want %v", err, createErr)
	}
	if created, committed, discarded := repo.counts(); created != 0 || committed != 0 || discarded != 0 {
		t.Fatalf("created %d, committed %d, discarded %d; want nothing", created, committed, discarded)
	}
}

func TestStoreDirectoryRejectsOtherObjectID(t *testing.T) {
	mod := testModule(t)

	err := mod.storeDirectory(dirRepo(t, mod), &plannedDir{Bytes: []byte("abc"), ID: contentID("other")})
	if err == nil || !strings.HasPrefix(err.Error(), "bug: committed as") {
		t.Fatalf("store = %v, want an error starting with %q", err, "bug: committed as")
	}
}

func TestDeleteClaimedDropsNoteOnDeleteError(t *testing.T) {
	mod := testModule(t)
	logs := dirErrorsCaptureLog(t, mod)
	repo := dirErrorsUseDeleteErr(t, mod, errors.New("disk"))
	id := contentID("listing")
	note := dirErrorsClaimedNote(t, mod, id, mod.clock.Now().UnixNano())

	deleted, err := mod.deleteClaimed(testContext(), repo, note)
	if deleted || err != nil {
		t.Fatalf("deleteClaimed = %v, %v; want false, nil", deleted, err)
	}
	if notes := dirErrorsNotes(t, mod, id); len(notes) != 0 {
		t.Fatalf("%d notes, want the claimed note gone", len(notes))
	}
	if !logs.has("delete replaced directory") {
		t.Fatal("the failed delete was not logged")
	}
}

func TestDeleteClaimedRestoresNoteOnCancel(t *testing.T) {
	mod := testModule(t)
	repo := dirErrorsUseDeleteErr(t, mod, context.Canceled)
	id := contentID("listing")
	notedAt := mod.clock.Now().Add(-time.Hour).UnixNano()
	note := dirErrorsClaimedNote(t, mod, id, notedAt)

	ctx, cancel := testContext().WithCancel()
	cancel()

	deleted, err := mod.deleteClaimed(ctx, repo, note)
	if deleted || !errors.Is(err, context.Canceled) {
		t.Fatalf("deleteClaimed = %v, %v; want false, %v", deleted, err, context.Canceled)
	}
	notes := dirErrorsNotes(t, mod, id)
	if len(notes) != 1 || notes[0].NotedAt != notedAt {
		t.Fatalf("notes = %+v, want one noted at %d", notes, notedAt)
	}
}

func TestDeleteClaimedCountsMissingObjectAsDeleted(t *testing.T) {
	mod := testModule(t)
	repo := dirErrorsUseDeleteErr(t, mod, objectsmod.ErrNotFound)
	id := contentID("listing")
	note := dirErrorsClaimedNote(t, mod, id, mod.clock.Now().UnixNano())

	deleted, err := mod.deleteClaimed(testContext(), repo, note)
	if !deleted || err != nil {
		t.Fatalf("deleteClaimed = %v, %v; want true, nil", deleted, err)
	}
	if notes := dirErrorsNotes(t, mod, id); len(notes) != 0 {
		t.Fatalf("%d notes, want none", len(notes))
	}
}

func TestCheckTokensReturnsFutureReadyAt(t *testing.T) {
	mod := testModule(t)
	vol := createVFS(t, mod, astral.GenerateIdentity())
	clk := dirClock(t, mod)
	clk.Advance(mod.config.DirectoryQuietTime)
	now := clk.Now()

	d := dirErrorsMustDue(t, mod, vol.Identity, now)
	d.ReadyAt = now.Add(5 * time.Second)

	if got := mod.checkTokens(d, now); !got.Equal(d.ReadyAt) {
		t.Fatalf("checkTokens = %v, want %v", got, d.ReadyAt)
	}
	// note: an estimate is kept with the pending entry, so an entry without a cost shows none was made.
	if p, ok := dirErrorsPending(mod, vol.Identity); !ok || p.cost != 0 || !p.readyAt.IsZero() {
		t.Fatalf("pending = %v, cost %d, ready at %v; want pending without an estimate", ok, p.cost, p.readyAt)
	}
}

func TestCheckTokensDropsVFSWithCachedRoot(t *testing.T) {
	mod := testModule(t)
	vol := createVFS(t, mod, astral.GenerateIdentity())
	clk := dirClock(t, mod)
	clk.Advance(mod.config.DirectoryQuietTime)
	if stepAll(mod) != 1 || cachedID(t, mod, vol.RootID) == nil {
		t.Fatal("the new VFS was not computed")
	}

	// note: the VFS is made pending without clearing a folder, so its root stays cached.
	mod.sched.noteChange(vol.Identity, clk.Now())
	clk.Advance(mod.config.DirectoryQuietTime)
	now := clk.Now()
	d := dirErrorsMustDue(t, mod, vol.Identity, now)
	if d.Cost != 0 {
		t.Fatalf("due cost %d, want 0", d.Cost)
	}

	if got := mod.checkTokens(d, now); !got.IsZero() {
		t.Fatalf("checkTokens = %v, want zero", got)
	}
	if _, ok := dirErrorsDue(mod, vol.Identity, now); ok || isPending(mod, vol.Identity) {
		t.Fatal("a VFS with a cached root is still due")
	}
}

func TestCheckTokensRetriesAfterEstimateError(t *testing.T) {
	mod := testModule(t)
	vol := createVFS(t, mod, astral.GenerateIdentity())
	clk := dirClock(t, mod)
	clk.Advance(mod.config.DirectoryQuietTime)
	now := clk.Now()
	d := dirErrorsMustDue(t, mod, vol.Identity, now)

	if err := mod.db.Exec("DROP TABLE vfs__entries").Error; err != nil {
		t.Fatalf("drop entries: %v", err)
	}

	want := now.Add(mod.config.DirectoryLongestWait)
	if got := mod.checkTokens(d, now); !got.Equal(want) {
		t.Fatalf("checkTokens = %v, want %v", got, want)
	}
	if p, ok := dirErrorsPending(mod, vol.Identity); !ok || !p.retryAt.Equal(want) {
		t.Fatalf("pending = %v, retry at %v; want a retry at %v", ok, p.retryAt, want)
	}
}

func TestRunBackgroundComputeRetriesMissingVFS(t *testing.T) {
	mod := testModule(t)
	logs := dirErrorsCaptureLog(t, mod)
	id := astral.GenerateIdentity()
	now := mod.clock.Now()

	if _, err := mod.computeVFS(id); !errors.Is(err, vfsapi.ErrNoSuchVFS) {
		t.Fatalf("computeVFS = %v, want %v", err, vfsapi.ErrNoSuchVFS)
	}

	mod.runBackgroundCompute(id, now)

	want := now.Add(mod.config.DirectoryLongestWait)
	if p, ok := dirErrorsPending(mod, id); !ok || !p.retryAt.Equal(want) {
		t.Fatalf("pending = %v, retry at %v; want a retry at %v", ok, p.retryAt, want)
	}
	if !logs.has("compute the directories of") {
		t.Fatal("the failed compute was not logged")
	}
}

func TestRunBackgroundComputeKeepsStoreFailurePending(t *testing.T) {
	mod := testModule(t)
	vol := createVFS(t, mod, astral.GenerateIdentity())
	clk := dirClock(t, mod)
	clk.Advance(mod.config.DirectoryQuietTime)
	repo := dirRepo(t, mod)
	repo.setFailCommit(true)
	logs := dirErrorsCaptureLog(t, mod)
	tokens := bucketTokens(mod, vol.Identity)
	now := clk.Now()

	mod.runBackgroundCompute(vol.Identity, now)

	want := now.Add(mod.config.DirectoryLongestWait)
	if p, ok := dirErrorsPending(mod, vol.Identity); !ok || !p.retryAt.Equal(want) {
		t.Fatalf("pending = %v, retry at %v; want a retry at %v", ok, p.retryAt, want)
	}
	if got := bucketTokens(mod, vol.Identity); got != tokens {
		t.Fatalf("bucket holds %v tokens, want %v: a failed store charges nothing", got, tokens)
	}
	if n := len(repo.directoryCommits()); n != 0 {
		t.Fatalf("%d directories stored, want none", n)
	}
	// why: the store logs its own failure, so the compute does not log errDirStore again.
	if !logs.has("store directory") || logs.has("compute the directories of") {
		t.Fatal("want the store failure logged and no compute failure")
	}
}
