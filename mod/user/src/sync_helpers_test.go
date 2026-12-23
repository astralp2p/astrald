package user

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/objects"
)

// TestSyncAliasRejectsAnAnswerThatIsNotInfo: a remote node that answers
// user.info with any other object is a protocol error, and no alias is set.
func TestSyncAliasRejectsAnAnswerThatIsNotInfo(t *testing.T) {
	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()
	mod, _ := newAliasModule(t, &astral.Ack{})
	dir := &recordingDir{}
	mod.Deps.Dir = dir

	peer := astral.GenerateIdentity()
	err := mod.syncAlias(ctx, peer)
	if err == nil || !strings.Contains(err.Error(), "protocol error: invalid object type") {
		t.Fatalf("syncAlias answered %v; want a protocol error naming the object type", err)
	}
	if alias := dir.aliasOf(peer); alias != "" {
		t.Fatalf("syncAlias set the alias %q; want none", alias)
	}
}

// pushFailingOnce is an objects module whose first push fails; it records the
// target of every push.
type pushFailingOnce struct {
	objects.Module

	mu     sync.Mutex
	failed bool
	pushed chan *astral.Identity
}

func (p *pushFailingOnce) Push(_ *astral.Context, target *astral.Identity, _ astral.Object) error {
	p.mu.Lock()
	first := !p.failed
	p.failed = true
	p.mu.Unlock()

	p.pushed <- target
	if first {
		return errors.New("push refused")
	}
	return nil
}

// TestPushToSiblingsReachesEverySiblingAfterAPushFails: a failed push to one
// sibling does not stop the push to the other.
func TestPushToSiblingsReachesEverySiblingAfterAPushFails(t *testing.T) {
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := pushFixture(t, []*astral.Identity{a, b}, []*astral.Identity{a, b})
	recorder := &pushFailingOnce{pushed: make(chan *astral.Identity, 4)}
	mod.Deps.Objects = recorder

	mod.PushToSiblings(astral.NewContext(nil), &astral.EOS{})

	reached := map[string]bool{}
	for range 2 {
		select {
		case target := <-recorder.pushed:
			reached[target.String()] = true
		case <-time.After(10 * time.Second):
			t.Fatalf("pushed to %d siblings; want both", len(reached))
		}
	}
	if !reached[a.String()] || !reached[b.String()] {
		t.Fatalf("pushed to %v; want both linked siblings %v and %v", reached, a, b)
	}
}
