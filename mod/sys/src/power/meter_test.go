package power

import (
	"testing"
	"testing/synctest"
	"time"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
)

func onBattery(level astral.Uint8) State {
	return State{Source: "battery", Battery: sysapi.Battery{Level: level, State: "discharging"}}
}

func TestAReportWinsOverTheDetectedState(t *testing.T) {
	detected := State{Source: "external", Battery: sysapi.Battery{Level: 50, State: "charging"}}
	battery := sysapi.Battery{Level: 84, State: "discharging"}
	for name, c := range map[string]struct {
		report Report
		want   State
	}{
		"nothing":    {Report{}, detected},
		"source":     {Report{Source: "battery"}, State{Source: "battery", Battery: detected.Battery}},
		"battery":    {Report{Battery: &battery}, State{Source: "external", Battery: sysapi.Battery{Level: 80, State: "discharging"}}},
		"both":       {Report{Source: "battery", Battery: &battery}, onBattery(80)},
		"no battery": {Report{Battery: &sysapi.Battery{}}, State{Source: "external"}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := c.report.over(detected); got != c.want {
				t.Fatalf("got %+v; want %+v", got, c.want)
			}
		})
	}
}

// meterTest drives a Meter as its user does: it calls Refresh when it is due.
type meterTest struct {
	*Meter
	device State // what a read finds
	report Report
}

func newMeterTest(device State) *meterTest {
	m := &meterTest{device: device}
	m.Meter = NewMeter(func() State { return m.device }, m.report)
	return m
}

// level returns the level m offers now.
func (m *meterTest) level() astral.Uint8 {
	s, _ := m.Offer(m.report)
	return s.Battery.Level
}

// wait lets d pass and returns the level m offers then.
func (m *meterTest) wait(d time.Duration) astral.Uint8 {
	for end := time.Now().Add(d); ; {
		_, refreshIn := m.Offer(m.report)
		if left := time.Until(end); left < refreshIn {
			time.Sleep(left)
			return m.level()
		}
		time.Sleep(refreshIn)
		m.Refresh()
	}
}

// TestTheLevelAloneIsRateLimited: a level change goes out once per 60 s, with the
// latest level.
func TestTheLevelAloneIsRateLimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMeterTest(State{Source: "external"})
		report := func(level astral.Uint8) {
			m.report.Battery = &sysapi.Battery{Level: level, State: "discharging"}
		}
		report(90)
		if got := m.level(); got != 90 {
			t.Fatalf("the battery appeared: level %v; want 90", got)
		}
		for _, level := range []astral.Uint8{85, 80, 75} {
			m.wait(5 * time.Second)
			report(level)
			if got := m.level(); got != 90 {
				t.Fatalf("a level change in the first 15 s: level %v; want 90 yet", got)
			}
		}
		if got := m.wait(44 * time.Second); got != 90 {
			t.Fatalf("59 s after the first level: level %v; want 90 yet", got)
		}
		if got := m.wait(time.Second); got != 75 {
			t.Fatalf("60 s after the first level: level %v; want 75", got)
		}
	})
}

// TestAHeldLevelThatReturnsIsNotOffered: a level that is back at the offered one
// when its time comes changes nothing.
func TestAHeldLevelThatReturnsIsNotOffered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMeterTest(onBattery(80))
		m.device = onBattery(75)
		if got := m.wait(readInterval); got != 75 {
			t.Fatalf("the first level change: level %v; want 75", got)
		}
		m.device = onBattery(70)
		if got := m.wait(readInterval); got != 75 {
			t.Fatalf("the second level change: level %v; want 75 yet", got)
		}
		m.device = onBattery(75)
		for range 300 {
			if got := m.wait(time.Second); got != 75 {
				t.Fatalf("offered level %v; want 75", got)
			}
		}
	})
}

// TestAHeldLevelIsReadAgainWhenDue: the level that goes out is a fresh reading,
// also when no poll is due.
func TestAHeldLevelIsReadAgainWhenDue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMeterTest(onBattery(80))
		m.wait(10 * time.Second)
		m.report.Battery = &sysapi.Battery{Level: 90, State: "discharging"}
		if got := m.level(); got != 90 {
			t.Fatalf("the first level change: level %v; want 90", got)
		}
		m.report.Battery = nil // the held level is the detected 80, due at 70 s

		if got := m.wait(55 * time.Second); got != 90 {
			t.Fatalf("55 s later: level %v; want 90 yet", got)
		}
		m.device = onBattery(65)
		if got := m.wait(5 * time.Second); got != 65 {
			t.Fatalf("60 s later: level %v; want the fresh 65", got)
		}
	})
}
