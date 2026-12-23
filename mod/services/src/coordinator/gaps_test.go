package coordinator

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/astral"
)

// note: SystemClock runs a scheduled function once its duration passes.
func TestSystemClockAfterFuncRunsTheFunction(t *testing.T) {
	fired := make(chan struct{})
	SystemClock{}.AfterFunc(time.Millisecond, func() { close(fired) })
	select {
	case <-fired:
	case <-time.After(5 * time.Second):
		t.Fatal("the function did not run within 5s")
	}
}

// note: Stop on a pending SystemClock timer cancels the call and reports true.
func TestSystemClockAfterFuncStopCancelsTheCall(t *testing.T) {
	fired := make(chan struct{})
	tm := SystemClock{}.AfterFunc(time.Hour, func() { close(fired) })
	if !tm.Stop() {
		t.Fatal("Stop on a pending timer returned false")
	}
	if tm.Stop() {
		t.Fatal("a second Stop returned true")
	}
	select {
	case <-fired:
		t.Fatal("a stopped timer ran its function")
	default:
	}
}

func TestDefaultConfigHoldsTheProvisionalTimings(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.InitialBudget != 5*time.Second {
		t.Errorf("InitialBudget = %v, want 5s", cfg.InitialBudget)
	}
	if cfg.RequestTimeout != 10*time.Second {
		t.Errorf("RequestTimeout = %v, want 10s", cfg.RequestTimeout)
	}
	if cfg.ProbeInterval != 60*time.Second {
		t.Errorf("ProbeInterval = %v, want 60s", cfg.ProbeInterval)
	}
	if cfg.MaxAskTimeouts != 2 {
		t.Errorf("MaxAskTimeouts = %v, want 2", cfg.MaxAskTimeouts)
	}
	if _, ok := cfg.Clock.(SystemClock); !ok {
		t.Errorf("Clock = %T, want SystemClock", cfg.Clock)
	}
}

// note: New fills a missing clock with SystemClock and allocates empty indexes.
func TestNewDefaultsANilClock(t *testing.T) {
	c := New(Config{})
	if _, ok := c.cfg.Clock.(SystemClock); !ok {
		t.Errorf("Clock = %T, want SystemClock", c.cfg.Clock)
	}
	if c.owners == nil || c.byName == nil || c.byCaller == nil {
		t.Errorf("nil index: owners %v, byName %v, byCaller %v", c.owners == nil, c.byName == nil, c.byCaller == nil)
	}
}

// note: New keeps a clock the caller supplies.
func TestNewKeepsTheGivenClock(t *testing.T) {
	clock := &fakeClock{}
	c := New(Config{Clock: clock})
	if c.cfg.Clock != clock {
		t.Errorf("Clock = %v, want the given fake clock", c.cfg.Clock)
	}
}

// note: an owed re-evaluation stays a probe only while every owe of it is a probe.
func TestAskSlotOweMergesWithAnOwedReevaluation(t *testing.T) {
	cases := []struct {
		name  string
		first bool
		then  bool
		want  bool
	}{
		{"change then probe", false, true, false},
		{"probe then change", true, false, false},
		{"probe then probe", true, true, true},
		{"change then change", false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sl := &askSlot{reevaluate: map[string]bool{}}
			sl.owe("x", tc.first)
			sl.owe("x", tc.then)
			got, ok := sl.reevaluate["x"]
			if !ok {
				t.Fatal("re-evaluation of x is not owed")
			}
			if got != tc.want {
				t.Errorf("probe = %v, want %v", got, tc.want)
			}
		})
	}
}

// note: gapsStream holds view as the latest view of k; a nil view leaves k unset.
func gapsStream(k offeringKey, view *services.Update) *Stream {
	st := &Stream{
		latest:         map[offeringKey]*services.Update{},
		unsentRemovals: map[offeringKey]services.RemovalCause{},
	}
	if view != nil {
		st.latest[k] = view
	}
	return st
}

func gapsView(provider *astral.Identity, available bool, info *astral.Bundle) *services.Update {
	return &services.Update{Available: astral.Bool(available), Name: "svc", ProviderID: provider, Info: info}
}

func TestStreamRepeats(t *testing.T) {
	provider := astral.GenerateIdentity()
	k := keyOf(provider, "svc")
	shown := gapsView(provider, true, info(0))

	t.Run("no latest view", func(t *testing.T) {
		st := gapsStream(k, nil)
		if st.repeats(k, gapsView(provider, true, info(0))) {
			t.Error("repeats = true without a latest view")
		}
	})
	t.Run("unavailable view", func(t *testing.T) {
		// why: latest equals u, so only the availability check can return false.
		st := gapsStream(k, gapsView(provider, false, info(0)))
		if st.repeats(k, gapsView(provider, false, info(0))) {
			t.Error("repeats = true for an unavailable view")
		}
	})
	t.Run("equal view with a pending removal", func(t *testing.T) {
		st := gapsStream(k, shown)
		st.unsentRemovals[k] = services.RemovalCause(0)
		if st.repeats(k, gapsView(provider, true, info(0))) {
			t.Error("repeats = true while a removal of k is unsent")
		}
	})
	t.Run("equal view", func(t *testing.T) {
		st := gapsStream(k, shown)
		if !st.repeats(k, gapsView(provider, true, info(0))) {
			t.Error("repeats = false for a view equal to the latest one")
		}
	})
	t.Run("different view", func(t *testing.T) {
		st := gapsStream(k, shown)
		if st.repeats(k, gapsView(provider, true, info(1))) {
			t.Error("repeats = true for a view with different info")
		}
	})
}
