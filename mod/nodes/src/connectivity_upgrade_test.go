package nodes

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/sig"
)

// connectivityUpgradeModule returns a ranked pool module whose context the returned cancel ends, and the peer its links lead to.
// why a child context: connectivityUpgrade ends its cooldown only when the module context ends.
func connectivityUpgradeModule(t *testing.T) (*Module, *astral.Identity, func()) {
	t.Helper()
	mod, remote := newRankedPool(t)
	ctx, cancel := mod.ctx.WithCancel()
	t.Cleanup(cancel)
	mod.ctx = ctx
	return mod, remote, cancel
}

// connectivityUpgradeGate returns the switch mod holds for remote's upgrades.
func connectivityUpgradeGate(t *testing.T, mod *Module, remote *astral.Identity) *sig.Switch {
	t.Helper()
	gate, ok := mod.upgraders.Get(remote.String())
	if !ok {
		t.Fatalf("no upgrade switch for %v", remote)
	}
	return gate
}

// stopConnectivityUpgrade cancels the module context and waits for remote's upgrade task to end.
func stopConnectivityUpgrade(t *testing.T, mod *Module, remote *astral.Identity, cancel func()) {
	t.Helper()
	gate := connectivityUpgradeGate(t, mod, remote)
	if !gate.Running() {
		t.Fatal("the upgrade task ended before the module context was cancelled; want it in its cooldown")
	}
	cancel()
	waitFor(t, "the upgrade task to end", func() bool { return !gate.Running() })
}

// migrationQueryRecorder is an astrald.Router that records the queries it routes and refuses each one.
type migrationQueryRecorder struct {
	mu      sync.Mutex
	id      *astral.Identity
	queries []*astral.InFlightQuery
}

func (r *migrationQueryRecorder) RouteQuery(_ *astral.Context, q *astral.InFlightQuery) (astral.Conn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queries = append(r.queries, q)
	return nil, errors.New("migration query refused")
}

func (r *migrationQueryRecorder) GuestID() *astral.Identity { return r.id }

func (r *migrationQueryRecorder) HostID() *astral.Identity { return r.id }

// routed returns the queries r has recorded.
func (r *migrationQueryRecorder) routed() []*astral.InFlightQuery {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.queries)
}

// recordMigrationQueries makes a migrationQueryRecorder the default astrald client until the test ends.
// why: migrateSession queries the responder through the process-wide astrald.Default(), so an attempted migration is visible only there.
func recordMigrationQueries(t *testing.T) *migrationQueryRecorder {
	t.Helper()
	rec := &migrationQueryRecorder{id: astral.GenerateIdentity()}
	astrald.SetDefault(astrald.New(rec))
	t.Cleanup(func() { astrald.SetDefault(nil) })
	return rec
}

// TestMigrateSessionsSkipsYoungIdleSession: an old link that holds only an open session younger than minSessionAge with no bytes migrates nothing.
// The aged session case shows that an attempted migration reaches the recorder.
func TestMigrateSessionsSkipsYoungIdleSession(t *testing.T) {
	for _, c := range []struct {
		name       string
		migratable bool
		queries    int
	}{
		{"young idle session", false, 0},
		{"aged session", true, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := recordMigrationQueries(t)
			mod, remote := newRankedPool(t)
			old := rankedLink(t, mod, remote, "tcp", true)
			target := rankedLink(t, mod, remote, "tcp", false)
			sess := openSession(t, old, c.migratable)

			mod.migrateSessions(old.id, target)

			queries := rec.routed()
			if len(queries) != c.queries {
				t.Fatalf("migrateSessions routed %v queries; want %v", len(queries), c.queries)
			}
			for _, q := range queries {
				if !q.Target.IsEqual(remote) || !strings.HasPrefix(string(q.QueryString), nodes.MethodMigrateSession) {
					t.Fatalf("migrateSessions routed %q to %v; want %v to %v", q.QueryString, q.Target, nodes.MethodMigrateSession, remote)
				}
			}
			if got, ok := old.mux.sessions.Get(sess.Nonce); !ok || got != sess {
				t.Fatal("the old link no longer holds the session")
			}
			if got := sess.getState(); got != stateOpen {
				t.Fatalf("session state %v; want open (%v)", got, stateOpen)
			}
			if n := target.mux.sessions.Len(); n != 0 {
				t.Fatalf("target link holds %v sessions; want none", n)
			}
		})
	}
}

// TestConnectivityUpgradeWithoutTargetSkipsMigration: with no other link to the peer and no NAT strategy, the upgrade migrates nothing and its task ends with the module context.
func TestConnectivityUpgradeWithoutTargetSkipsMigration(t *testing.T) {
	mod, remote, cancel := connectivityUpgradeModule(t)
	calls := recordMigrations(mod)
	old := rankedLink(t, mod, remote, "tcp", true)

	mod.connectivityUpgrade(&nodes.LinkPressureEvent{RemoteIdentity: remote, LinkID: old.id})

	// note: the NAT retrieval has finished once its linker exists and its watcher has left the pool.
	waitFor(t, "the NAT retrieval to finish", func() bool {
		_, ok := mod.linkPool.linkers.Get(remote.String())
		return ok && mod.linkPool.watchers.Count() == 0
	})
	stopConnectivityUpgrade(t, mod, remote, cancel)

	if n := len(calls); n != 0 {
		t.Fatalf("upgrade migrated %v times; want none", n)
	}
	if err := old.Err(); err != nil {
		t.Fatalf("old link closed with %v; want it open", err)
	}
}

// TestConnectivityUpgradePrefersLinkWithoutPressure: of the other links to the peer, the upgrade migrates to the one with no pressure detector, in every pool order.
func TestConnectivityUpgradePrefersLinkWithoutPressure(t *testing.T) {
	for _, c := range []struct {
		name        string
		hasPressure []bool
	}{
		{"pressured first", []bool{true, false}},
		{"unpressured first", []bool{false, true, true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			mod, remote, cancel := connectivityUpgradeModule(t)
			calls := recordMigrations(mod)
			// why one network: an equal rank keeps retireLink out of the upgrade.
			old := rankedLink(t, mod, remote, "tcp", true)
			var want *Link
			for _, withPressure := range c.hasPressure {
				if withPressure {
					rankedLink(t, mod, remote, "tcp", true, pressured(false))
					continue
				}
				want = rankedLink(t, mod, remote, "tcp", true)
			}

			mod.connectivityUpgrade(&nodes.LinkPressureEvent{RemoteIdentity: remote, LinkID: old.id})

			select {
			case m := <-calls:
				if m.old != old.id || m.target != want {
					t.Fatalf("upgrade migrated %v to %v; want %v to the link without pressure %v", m.old, m.target.id, old.id, want.id)
				}
			case <-time.After(effectTimeout):
				t.Fatal("the upgrade migrated nothing")
			}
			stopConnectivityUpgrade(t, mod, remote, cancel)
		})
	}
}

// TestConnectivityUpgradeReusesSwitchDuringCooldown: a second pressure event for the peer during the first upgrade's cooldown reuses the peer's switch and starts no second upgrade.
func TestConnectivityUpgradeReusesSwitchDuringCooldown(t *testing.T) {
	mod, remote, cancel := connectivityUpgradeModule(t)
	calls := recordMigrations(mod)
	old := rankedLink(t, mod, remote, "tcp", true)
	target := rankedLink(t, mod, remote, "tcp", true)
	event := &nodes.LinkPressureEvent{RemoteIdentity: remote, LinkID: old.id}

	mod.connectivityUpgrade(event)
	select {
	case m := <-calls:
		if m.old != old.id || m.target != target {
			t.Fatalf("upgrade migrated %v to %v; want %v to %v", m.old, m.target.id, old.id, target.id)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the first upgrade migrated nothing")
	}
	gate := connectivityUpgradeGate(t, mod, remote)

	mod.connectivityUpgrade(event)

	if got := connectivityUpgradeGate(t, mod, remote); got != gate {
		t.Fatal("the second event replaced the peer's upgrade switch; want the first one reused")
	}
	// note: stopping waits for the latest task, so a second upgrade would have recorded its migration by then.
	stopConnectivityUpgrade(t, mod, remote, cancel)
	if n := len(calls); n != 0 {
		t.Fatalf("the second event migrated %v more times; want none", n)
	}
}
