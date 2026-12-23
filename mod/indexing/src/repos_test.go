package indexing

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/indexing"
)

// reposFixture is a module whose repos tree holds the named repos.
func reposFixture(t *testing.T, ctx *astral.Context, names ...string) (*Module, *memNode) {
	t.Helper()

	repos := newMemNode(nil, "")
	for _, name := range names {
		if _, err := repos.Create(ctx, name); err != nil {
			t.Fatalf("create repo %q: %v", name, err)
		}
	}
	return &Module{repos: repos}, repos
}

func repoNames(t *testing.T, ctx *astral.Context, repos *memNode) map[string]bool {
	t.Helper()

	subs, err := repos.Sub(ctx)
	if err != nil {
		t.Fatalf("list repos: %v", err)
	}
	names := map[string]bool{}
	for name := range subs {
		names[name] = true
	}
	return names
}

func TestDisableRepoStopsSyncAndRemovesTheRepo(t *testing.T) {
	ctx := indexersTestContext(t)
	mod, repos := reposFixture(t, ctx, "music", "photos")
	var canceled atomic.Int32
	mod.syncing.Set("music", func() { canceled.Add(1) })

	if err := mod.DisableRepo(ctx, "music"); err != nil {
		t.Fatalf("DisableRepo: %v", err)
	}

	if got := canceled.Load(); got != 1 {
		t.Errorf("sync canceled %d times; want 1", got)
	}
	if got := mod.enabledRepos(); len(got) != 0 {
		t.Errorf("enabledRepos: got %v; want none", got)
	}
	if got := repoNames(t, ctx, repos); got["music"] || !got["photos"] {
		t.Errorf("persisted repos: got %v; want only photos", got)
	}
}

func TestDisableRepoNeverEnabledChangesNothing(t *testing.T) {
	ctx := indexersTestContext(t)
	mod, repos := reposFixture(t, ctx, "photos")

	if err := mod.DisableRepo(ctx, "music"); err != nil {
		t.Fatalf("DisableRepo: %v", err)
	}

	if got := repoNames(t, ctx, repos); len(got) != 1 || !got["photos"] {
		t.Errorf("persisted repos: got %v; want only photos", got)
	}
}

func TestDisableRepoReturnsAReposTreeFailure(t *testing.T) {
	ctx := indexersTestContext(t)
	mod, repos := reposFixture(t, ctx, "music")
	mod.repos = &failingNode{Node: repos, subErr: errBoom}

	if err := mod.DisableRepo(ctx, "music"); !errors.Is(err, errBoom) {
		t.Fatalf("DisableRepo: got %v, want %v", err, errBoom)
	}
}

func TestStopRepoSyncUnknownRepoIsNotSyncing(t *testing.T) {
	mod := &Module{}

	if err := mod.stopRepoSync("music"); !errors.Is(err, indexing.ErrRepoNotSyncing) {
		t.Fatalf("stopRepoSync: got %v, want %v", err, indexing.ErrRepoNotSyncing)
	}
}
