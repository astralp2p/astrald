package fs

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

// note: watchRepositoryEventsRepository returns a watch repository over root with an indexer and one indexed file.
func watchRepositoryEventsRepository(t *testing.T) (repo *WatchRepository, path string) {
	t.Helper()

	root := t.TempDir()
	repo = testWatchRepository(t, root)
	repo.mod.indexer = NewIndexer(repo.mod)
	path = filepath.Join(root, "a.mp3")
	indexFile(t, repo, path, []byte("a"))

	return repo, path
}

// note: TestWatchRepositoryOnChangeRequeuesPath: a changed file is marked for a check and queued for the indexer.
func TestWatchRepositoryOnChangeRequeuesPath(t *testing.T) {
	repo, path := watchRepositoryEventsRepository(t)

	repo.onChange(path)

	row, err := repo.mod.db.FindByPath(path)
	if err != nil {
		t.Fatalf("FindByPath: %v", err)
	}
	if row.UpdatedAt != 0 {
		t.Errorf("updated_at = %v, want 0", row.UpdatedAt)
	}
	if queued := drainWorkqueue(repo.mod.indexer); !slices.Equal(queued, []string{path}) {
		t.Errorf("queued = %v, want [%v]", queued, path)
	}
}

// note: TestWatchRepositoryOnRemoveDeletesRow: a removed file leaves the index.
func TestWatchRepositoryOnRemoveDeletesRow(t *testing.T) {
	repo, path := watchRepositoryEventsRepository(t)

	repo.onRemove(path)

	indexerWorkerRequireGone(t, repo.mod.db, path)
}

// note: TestWatchRepositoryCreateIsUnsupported: a watch repository refuses writes.
func TestWatchRepositoryCreateIsUnsupported(t *testing.T) {
	repo := testWatchRepository(t, t.TempDir())

	w, err := repo.Create(astral.NewContext(nil), nil)
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Create error = %v, want %v", err, errors.ErrUnsupported)
	}
	if w != nil {
		t.Errorf("Create writer = %v, want nil", w)
	}
}
