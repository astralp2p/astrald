package nodes

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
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

// TestMigrateSessionsSkipsYoungIdleSession: an old link that holds only an open session younger than minSessionAge with no bytes migrates nothing.
func TestMigrateSessionsSkipsYoungIdleSession(t *testing.T) {
	mod, remote := newRankedPool(t)
	old := rankedLink(t, mod, remote, "tcp", true)
	target := rankedLink(t, mod, remote, "tcp", false)
	sess := openSession(t, old, false)

	// why a deadline: an attempted migration dials the responder and can block for migrateSessionTimeout.
	done := make(chan struct{})
	go func() {
		defer close(done)
		mod.migrateSessions(old.id, target)
	}()
	select {
	case <-done:
	case <-time.After(effectTimeout):
		t.Fatal("migrateSessions did not return; want it to skip the young idle session")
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
		name  string
		order []bool // true marks a link with a pressure detector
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
			for _, hasPressure := range c.order {
				if hasPressure {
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
