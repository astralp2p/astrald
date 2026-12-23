package fs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/resources"
)

// loaderAssets answers Res with res and nothing else.
//
// note: the embedded nil interface panics on any method other than Res.
type loaderAssets struct {
	assets.Assets
	res resources.Resources
}

func (a loaderAssets) Res() resources.Resources { return a.res }

func newLoaderModule(t *testing.T, res resources.Resources) (*Module, *memObjects) {
	t.Helper()

	logger := log.New(astral.GenerateIdentity())
	logger.SetFilter(func(*log.Entry) bool { return false })

	store := &memObjects{repos: map[string]objects.Repository{}}
	mod := &Module{
		Deps:   Deps{Objects: store},
		assets: loaderAssets{res: res},
		log:    logger,
		ctx:    astral.NewContext(nil),
	}
	return mod, store
}

// TestAddDefaultRepo_NeedsFileResources: assets backed by anything but file resources have no
// data directory, so no default repository is added.
func TestAddDefaultRepo_NeedsFileResources(t *testing.T) {
	mod, store := newLoaderModule(t, resources.NewMemResources())

	mod.addDefaultRepo()

	if len(store.repos) != 0 {
		t.Fatalf("registered %v; want none", store.repos)
	}
}

// TestAddDefaultRepo_KeepsExistingRepo: a repository already named data is left alone and
// no directory is created.
func TestAddDefaultRepo_KeepsExistingRepo(t *testing.T) {
	res, err := resources.NewFileResources(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	mod, store := newLoaderModule(t, res)
	existing := NewRepository(mod, "mine", t.TempDir())
	store.repos[DefaultRepoName] = existing

	mod.addDefaultRepo()

	if store.repos[DefaultRepoName] != objects.Repository(existing) {
		t.Fatalf("registered %#v; want the existing repository kept", store.repos[DefaultRepoName])
	}
	if _, err := os.Stat(filepath.Join(res.DataRoot(), "data")); !os.IsNotExist(err) {
		t.Fatalf("stat data dir = %v; want not exist", err)
	}
}

// TestAddDefaultRepo_CreatesDataDirectory: the default repository is the data directory under
// the data root, created with mode 0700, registered as data.
func TestAddDefaultRepo_CreatesDataDirectory(t *testing.T) {
	res, err := resources.NewFileResources(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	mod, store := newLoaderModule(t, res)
	dir := filepath.Join(res.DataRoot(), "data")

	mod.addDefaultRepo()

	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatalf("stat %v = (%v, %v); want a directory with mode 0700", dir, info, err)
	}
	repo, ok := store.repos[DefaultRepoName].(*Repository)
	if !ok || repo.root != dir {
		t.Fatalf("registered %#v; want a repository at %v", store.repos, dir)
	}
	t.Cleanup(func() { store.RemoveRepository(DefaultRepoName) })
}

// TestAddDefaultRepo_BlockedDataDirectory: a file where the data directory belongs leaves no
// default repository.
func TestAddDefaultRepo_BlockedDataDirectory(t *testing.T) {
	res, err := resources.NewFileResources(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	mod, store := newLoaderModule(t, res)
	if err := os.WriteFile(filepath.Join(res.DataRoot(), "data"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	mod.addDefaultRepo()

	if len(store.repos) != 0 {
		t.Fatalf("registered %v; want none", store.repos)
	}
}

// TestAddDefaultRepo_RefusedRoot: a data directory already claimed by a live repository leaves
// no default repository.
func TestAddDefaultRepo_RefusedRoot(t *testing.T) {
	res, err := resources.NewFileResources(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	mod, store := newLoaderModule(t, res)
	dir := filepath.Join(res.DataRoot(), "data")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	other := NewRepository(mod, "other", dir)
	if err := mod.addRepository("other", other); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mod.releaseRoot(other) })

	mod.addDefaultRepo()

	if store.repos[DefaultRepoName] != nil {
		t.Fatalf("registered %#v; want no default repository", store.repos[DefaultRepoName])
	}
}
