package indexing

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/mod/objects"
)

// lookupSignalObjects is an Objects module without repositories that reports each lookup.
type lookupSignalObjects struct {
	objects.Module
	looked chan string
}

func (o lookupSignalObjects) GetRepository(name string) objects.Repository {
	o.looked <- name
	return nil
}

func TestRunReturnsTheReposTreeFailure(t *testing.T) {
	ctx := indexersTestContext(t)
	mod := &Module{repos: &failingNode{Node: newMemNode(nil, ""), subErr: errBoom}}

	if err := mod.Run(ctx); !errors.Is(err, errBoom) {
		t.Fatalf("Run: got %v, want %v", err, errBoom)
	}
}

func TestRunStartsSyncForEveryPersistedRepoAndReturnsOnCancel(t *testing.T) {
	ctx, cancel := indexersTestContext(t).WithCancel()
	mod, _ := reposFixture(t, ctx, "music")
	looked := make(chan string, 1)
	mod.Objects = lookupSignalObjects{looked: looked}
	mod.log = &log.Logger{}
	cancel()

	if err := mod.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := mod.enabledRepos(); len(got) != 1 || got[0] != "music" {
		t.Fatalf("enabledRepos: got %v, want [music]", got)
	}

	// note: waiting for the lookup keeps the sync goroutine inside the test.
	select {
	case name := <-looked:
		if name != "music" {
			t.Fatalf("sync looked up repository %q; want music", name)
		}
	case <-indexersTestContext(t).Done():
		t.Fatal("no sync started for music")
	}
}
