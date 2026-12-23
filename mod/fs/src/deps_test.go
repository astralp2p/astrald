package fs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/lib/paths"
	fsmod "github.com/astralp2p/astrald/mod/fs"
	"github.com/astralp2p/astrald/mod/objects"
)

// recordingObjects records the repositories a caller registers and answers nothing else.
type recordingObjects struct {
	objects.Module
	added []string
}

func (o *recordingObjects) AddRepository(name string, _ objects.Repository) error {
	o.added = append(o.added, name)
	return nil
}

func (o *recordingObjects) AddGroup(string, string) error { return nil }

// TestAddConfigRepos_FailedRepoDoesNotSkipTheRest: a read-only repo that cannot be built
// is logged and skipped, and a writable repo configured alongside it is still registered.
func TestAddConfigRepos_FailedRepoDoesNotSkipTheRest(t *testing.T) {
	logger := log.New(astral.GenerateIdentity())

	// why: the filter gates the writer, so the lines this loop logs stay out of the
	// test binary's output.
	logger.SetFilter(func(*log.Entry) bool { return false })

	// why: a relative path is refused by NewWatchRepository before it stats anything,
	// so the failing repo needs neither a directory on disk nor mod.indexer.
	repos := map[string]RepoConfig{
		"broken":   {Label: "broken", Path: "relative"},
		"writable": {Label: "writable", Path: t.TempDir(), Writable: true},
	}

	// why: Repos is a map and Go randomizes range order, so one pass visits "broken"
	// before "writable" only half the time. Repeating makes an error scoped to
	// addConfigRepos rather than to the iteration certain to show.
	for pass := 0; pass < 50; pass++ {
		store := &recordingObjects{}
		mod := &Module{Deps: Deps{Objects: store}, log: logger}
		mod.config.Repos = repos

		mod.addConfigRepos()

		if len(store.added) != 1 || store.added[0] != "writable" {
			t.Fatalf("pass %d: want [writable], got %v", pass, store.added)
		}
	}
}

// TestAddConfigRepos_RelativePathRefused: a config repo with a relative path is not registered,
// writable or not.
func TestAddConfigRepos_RelativePathRefused(t *testing.T) {
	logger := log.New(astral.GenerateIdentity())
	logger.SetFilter(func(*log.Entry) bool { return false })

	t.Chdir(t.TempDir())
	if err := os.Mkdir("relative", 0700); err != nil {
		t.Fatal(err)
	}

	store := &recordingObjects{}
	mod := &Module{Deps: Deps{Objects: store}, log: logger}
	mod.config.Repos = map[string]RepoConfig{
		"relative": {Label: "relative", Path: "relative", Writable: true},
		"absolute": {Label: "absolute", Path: t.TempDir(), Writable: true},
	}

	mod.addConfigRepos()

	if len(store.added) != 1 || store.added[0] != "absolute" {
		t.Fatalf("registered repos = %v, want [absolute]", store.added)
	}
}

func TestConfigRepoPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.Mkdir(filepath.Join(home, "repo"), 0700); err != nil {
		t.Fatal(err)
	}

	if got, err := configRepoPath("~/repo/"); err != nil || got != filepath.Join(home, "repo") {
		t.Fatalf("configRepoPath(~/repo/) = (%q, %v), want (%q, nil)", got, err, filepath.Join(home, "repo"))
	}
	if _, err := configRepoPath("repo"); !errors.Is(err, paths.ErrNotAbsolute) {
		t.Fatalf("configRepoPath(relative) error = %v, want %v", err, paths.ErrNotAbsolute)
	}
	if _, err := configRepoPath(filepath.Join(home, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("configRepoPath(missing) error = %v, want fs.ErrNotExist", err)
	}
}

// TestNewRepo_Writable: a writable config builds a repository with the config's label and
// path, marked persisted as asked.
func TestNewRepo_Writable(t *testing.T) {
	mod, _ := newAttachModule(t, &attachAuth{})
	dir := t.TempDir()

	built, err := mod.newRepo(RepoConfig{Label: "L", Path: dir, Writable: true}, true)
	if err != nil {
		t.Fatal(err)
	}

	repo, ok := built.(*Repository)
	if !ok {
		t.Fatalf("built %T; want *Repository", built)
	}
	if repo.label != "L" || repo.root != dir || !repo.persisted {
		t.Fatalf("built label %q root %q persisted %v; want L, %q, true", repo.label, repo.root, repo.persisted, dir)
	}
}

// TestNewRepo_ReadOnly: a read-only config builds a watch repository, marked persisted as
// asked, whose directory the indexer then holds as a root.
func TestNewRepo_ReadOnly(t *testing.T) {
	mod, _ := newAttachModule(t, &attachAuth{})
	// note: removing a persisted repository deletes its tree entry, so the module needs a tree.
	mod.Tree = &memTree{root: newMemNode(nil, "")}
	dir := t.TempDir()

	built, err := mod.newRepo(RepoConfig{Label: "W", Path: dir}, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { built.(*WatchRepository).AfterRemoved("w") })

	repo, ok := built.(*WatchRepository)
	if !ok {
		t.Fatalf("built %T; want *WatchRepository", built)
	}
	if !repo.persisted {
		t.Fatal("want a persisted watch repository")
	}
	if !mod.indexer.roots.Contains(dir) {
		t.Fatalf("want %v among the indexer roots", dir)
	}
}

// TestNewRepo_RefusesRelativeReadOnlyPath: a read-only config with a relative path is not built.
func TestNewRepo_RefusesRelativeReadOnlyPath(t *testing.T) {
	mod, _ := newAttachModule(t, &attachAuth{})

	repo, err := mod.newRepo(RepoConfig{Path: "rel/dir"}, false)

	if !errors.Is(err, fsmod.ErrNotAbsolute) || repo != nil {
		t.Fatalf("newRepo(relative) = (%v, %v); want (nil, %v)", repo, err, fsmod.ErrNotAbsolute)
	}
}
