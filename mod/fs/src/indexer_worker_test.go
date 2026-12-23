package fs

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/mod/fs"
	"gorm.io/gorm"
)

// note: indexerWorkerWait bounds every blocking wait in the indexer tests.
const indexerWorkerWait = 10 * time.Second

// note: indexerWorkerIndexer returns an indexer over an in-memory index with the given roots.
func indexerWorkerIndexer(t *testing.T, roots ...string) *Indexer {
	t.Helper()

	repo := testWatchRepository(t, "/")
	repo.mod.log = &log.Logger{}
	indexer := NewIndexer(repo.mod)
	for _, root := range roots {
		if err := indexer.addRoot(root); err != nil {
			t.Fatalf("addRoot(%v): %v", root, err)
		}
	}

	return indexer
}

// note: indexerWorkerStart runs one worker and returns a function that cancels it and waits for it to return.
func indexerWorkerStart(t *testing.T, indexer *Indexer) (stop func()) {
	t.Helper()

	ctx, cancel := astral.NewContext(nil).WithCancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		indexer.worker(ctx)
	}()

	stop = func() {
		cancel()
		select {
		case <-done:
		case <-time.After(indexerWorkerWait):
			t.Fatalf("worker did not return after cancel")
		}
	}
	t.Cleanup(stop)

	return stop
}

// note: indexerWorkerAwaitIndexed waits for the IndexEvent of path on events and returns it.
func indexerWorkerAwaitIndexed(t *testing.T, events *sig.Queue[IndexEvent], path string) IndexEvent {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), indexerWorkerWait)
	defer cancel()

	for event := range sig.Subscribe(ctx, events) {
		if event.Path == path {
			return event
		}
	}

	t.Fatalf("no IndexEvent for %v", path)
	return IndexEvent{}
}

// note: indexerWorkerRoots returns the sorted roots of indexer.
func indexerWorkerRoots(indexer *Indexer) []string {
	roots := indexer.roots.Clone()
	slices.Sort(roots)
	return roots
}

// note: indexerWorkerRequireGone fails unless the index holds no live row for path.
func indexerWorkerRequireGone(t *testing.T, db *DB, path string) {
	t.Helper()

	if _, err := db.FindByPath(path); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("FindByPath(%v) error = %v, want %v", path, err, gorm.ErrRecordNotFound)
	}
}

// note: indexerWorkerRequireLive fails unless the index holds a live row for path.
func indexerWorkerRequireLive(t *testing.T, db *DB, path string) *dbLocalFile {
	t.Helper()

	row, err := db.FindByPath(path)
	if err != nil {
		t.Fatalf("FindByPath(%v): %v", path, err)
	}
	return row
}

// note: indexerWorkerRequireSoftDeleted fails unless the index keeps a row for path with deleted_at set.
func indexerWorkerRequireSoftDeleted(t *testing.T, db *DB, path string) {
	t.Helper()

	var row dbLocalFile
	if err := db.Where("path = ?", path).First(&row).Error; err != nil {
		t.Fatalf("find row of %v: %v", path, err)
	}
	if row.DeletedAt == nil {
		t.Errorf("deleted_at of %v = nil, want set", path)
	}
}

// note: indexerWorkerDropIndex removes the index table so every query of db fails.
func indexerWorkerDropIndex(t *testing.T, db *DB) {
	t.Helper()

	if err := db.Migrator().DropTable(&dbLocalFile{}); err != nil {
		t.Fatalf("drop index: %v", err)
	}
}

// note: TestIndexerWorkerIndexesQueuedFile: a queued file under a root is hashed into the index
// and announced to subscribers.
func TestIndexerWorkerIndexesQueuedFile(t *testing.T) {
	root := t.TempDir()
	indexer := indexerWorkerIndexer(t, root)
	path := filepath.Join(root, "a")
	writeFile(t, path, []byte("a"))

	events := indexer.subscribe()
	defer indexer.unsubscribe()
	indexerWorkerStart(t, indexer)

	indexer.enqueue(path)

	want := resolveString(t, "a")
	event := indexerWorkerAwaitIndexed(t, events, path)
	if !event.ObjectID.IsEqual(want) {
		t.Errorf("event ObjectID = %v, want %v", event.ObjectID, want)
	}

	row := indexerWorkerRequireLive(t, indexer.mod.db, path)
	if !row.DataID.IsEqual(want) {
		t.Errorf("DataID = %v, want %v", row.DataID, want)
	}
}

// note: TestIndexerWorkerSoftDeletesPathOutsideRoots: a queued path outside every root leaves the index
// once the worker stops.
func TestIndexerWorkerSoftDeletesPathOutsideRoots(t *testing.T) {
	root := t.TempDir()
	indexer := indexerWorkerIndexer(t, root)
	// why: a real file with a stale mod time keeps a live row if the root filter lets checkAndFix re-index it.
	outside := filepath.Join(t.TempDir(), "a")
	writeFile(t, outside, []byte("other"))
	indexPath(t, indexer.mod.db, outside, resolveString(t, "other"), 1)

	inside := filepath.Join(root, "b")
	writeFile(t, inside, []byte("b"))

	events := indexer.subscribe()
	defer indexer.unsubscribe()
	stop := indexerWorkerStart(t, indexer)

	// why: the single worker takes the queue in order, so the event of the later path follows the earlier path's handling.
	indexer.enqueue(outside)
	indexer.enqueue(inside)
	indexerWorkerAwaitIndexed(t, events, inside)

	// why: the soft delete is batched, and the batch is flushed by the time the worker returns.
	stop()

	indexerWorkerRequireGone(t, indexer.mod.db, outside)
	indexerWorkerRequireSoftDeleted(t, indexer.mod.db, outside)
	indexerWorkerRequireLive(t, indexer.mod.db, inside)
}

// note: TestIndexerDeletePath: deletePath removes the row of the path.
func TestIndexerDeletePath(t *testing.T) {
	indexer := indexerWorkerIndexer(t, "/r")
	indexPath(t, indexer.mod.db, "/r/a", resolveString(t, "a"), 1)

	if err := indexer.deletePath("/r/a"); err != nil {
		t.Fatalf("deletePath: %v", err)
	}

	indexerWorkerRequireGone(t, indexer.mod.db, "/r/a")
}

// note: TestIndexerDeletePathReportsDBError: deletePath returns the error of a failing index.
func TestIndexerDeletePathReportsDBError(t *testing.T) {
	indexer := indexerWorkerIndexer(t, "/r")
	indexerWorkerDropIndex(t, indexer.mod.db)

	if err := indexer.deletePath("/r/a"); err == nil {
		t.Fatal("deletePath = nil, want the index error")
	}
}

// note: TestIndexerRequeuePathQueuesOnce: requeuePath invalidates the row and queues the path once,
// however often it is called before a worker takes it.
func TestIndexerRequeuePathQueuesOnce(t *testing.T) {
	indexer := indexerWorkerIndexer(t, "/r")
	indexPath(t, indexer.mod.db, "/r/a", resolveString(t, "a"), 1)

	for range 2 {
		if err := indexer.requeuePath("/r/a"); err != nil {
			t.Fatalf("requeuePath: %v", err)
		}
	}

	if row := indexerWorkerRequireLive(t, indexer.mod.db, "/r/a"); row.UpdatedAt != 0 {
		t.Errorf("updated_at = %v, want 0", row.UpdatedAt)
	}
	if queued := drainWorkqueue(indexer); !slices.Equal(queued, []string{"/r/a"}) {
		t.Errorf("queued = %v, want [/r/a]", queued)
	}
}

// note: TestIndexerRequeuePathReportsDBError: requeuePath returns the error of a failing index and queues nothing.
func TestIndexerRequeuePathReportsDBError(t *testing.T) {
	indexer := indexerWorkerIndexer(t, "/r")
	indexerWorkerDropIndex(t, indexer.mod.db)

	if err := indexer.requeuePath("/r/a"); err == nil {
		t.Fatal("requeuePath = nil, want the index error")
	}
	if queued := drainWorkqueue(indexer); len(queued) != 0 {
		t.Errorf("queued = %v, want none", queued)
	}
}

// note: TestIndexerRemoveRootKeepsNarrowerRoot: removing a root drops its rows except those under a narrower root.
func TestIndexerRemoveRootKeepsNarrowerRoot(t *testing.T) {
	indexer := indexerWorkerIndexer(t, "/r", "/r/sub")
	indexPath(t, indexer.mod.db, "/r/a", resolveString(t, "a"), 1)
	indexPath(t, indexer.mod.db, "/r/sub/b", resolveString(t, "b"), 1)

	if err := indexer.removeRoot("/r"); err != nil {
		t.Fatalf("removeRoot: %v", err)
	}

	indexerWorkerRequireGone(t, indexer.mod.db, "/r/a")
	indexerWorkerRequireLive(t, indexer.mod.db, "/r/sub/b")
	if roots := indexerWorkerRoots(indexer); !slices.Equal(roots, []string{"/r/sub"}) {
		t.Errorf("roots = %v, want [/r/sub]", roots)
	}
}

// note: TestIndexerRemoveRootUnderWiderRoot: removing a root inside a wider root keeps every row.
func TestIndexerRemoveRootUnderWiderRoot(t *testing.T) {
	indexer := indexerWorkerIndexer(t, "/r", "/r/sub")
	indexPath(t, indexer.mod.db, "/r/a", resolveString(t, "a"), 1)
	indexPath(t, indexer.mod.db, "/r/sub/b", resolveString(t, "b"), 1)

	if err := indexer.removeRoot("/r/sub"); err != nil {
		t.Fatalf("removeRoot: %v", err)
	}

	indexerWorkerRequireLive(t, indexer.mod.db, "/r/a")
	indexerWorkerRequireLive(t, indexer.mod.db, "/r/sub/b")
	if roots := indexerWorkerRoots(indexer); !slices.Equal(roots, []string{"/r"}) {
		t.Errorf("roots = %v, want [/r]", roots)
	}
}

// note: TestIndexerRemoveRootRelative: a relative narrower root makes removeRoot fail with fs.ErrNotAbsolute.
func TestIndexerRemoveRootRelative(t *testing.T) {
	indexer := indexerWorkerIndexer(t, "rel", "rel/sub")

	if err := indexer.removeRoot("rel"); !errors.Is(err, fs.ErrNotAbsolute) {
		t.Errorf("removeRoot = %v, want %v", err, fs.ErrNotAbsolute)
	}
	if roots := indexerWorkerRoots(indexer); !slices.Equal(roots, []string{"rel", "rel/sub"}) {
		t.Errorf("roots = %v, want [rel rel/sub]", roots)
	}
}

// note: TestIndexerRemoveRootReportsDBError: removeRoot returns the error of a failing index.
func TestIndexerRemoveRootReportsDBError(t *testing.T) {
	indexer := indexerWorkerIndexer(t, "/r")
	indexerWorkerDropIndex(t, indexer.mod.db)

	if err := indexer.removeRoot("/r"); err == nil {
		t.Fatal("removeRoot = nil, want the index error")
	}
}
