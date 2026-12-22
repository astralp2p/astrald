package fs

import (
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// note: moduleRunEntries is a log.EntryLogger that forwards every entry it has room for to a channel.
type moduleRunEntries chan *log.Entry

// why: the logger calls LogEntry under its root mutex, so a full channel drops the entry instead of blocking every logger.
func (c moduleRunEntries) LogEntry(e *log.Entry) {
	select {
	case c <- e:
	default:
	}
}

// note: moduleRunAwaitLine waits for an entry whose text starts with prefix.
func moduleRunAwaitLine(t *testing.T, entries moduleRunEntries, prefix string) {
	t.Helper()

	deadline := time.After(10 * time.Second)
	for {
		select {
		case e := <-entries:
			var line string
			for _, obj := range e.Objects {
				line += astral.Stringify(obj)
			}
			if strings.HasPrefix(line, prefix) {
				return
			}
		case <-deadline:
			t.Fatalf("no log line starting with %q", prefix)
		}
	}
}

// note: TestModuleRunReturnsOnCanceledContext: Run keeps the context, returns nil once it is done,
// and the indexer init it starts stops on the same context.
func TestModuleRunReturnsOnCanceledContext(t *testing.T) {
	repo := testWatchRepository(t, t.TempDir())
	mod := repo.mod
	entries := make(moduleRunEntries, 16)
	mod.log = &log.Logger{}
	mod.log.AddLogger(entries)
	mod.indexer = NewIndexer(mod)

	// why: init re-checks every row on startup, so this row makes init queue work and meet the canceled context.
	indexPath(t, mod.db, "/r/a", resolveString(t, "a"), 1)

	ctx, cancel := astral.NewContext(nil).WithCancel()
	cancel()

	// note: Run starts 4 workers that the test cannot join; on the canceled context each flushes an empty batch, runs no query, and returns.

	if err := mod.Run(ctx); err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
	if mod.ctx != ctx {
		t.Errorf("mod.ctx = %p, want the Run context %p", mod.ctx, ctx)
	}

	// why: the init goroutine outlives Run; its last act is this log line, so the test ends after its index access.
	moduleRunAwaitLine(t, entries, "indexer init error")
}
