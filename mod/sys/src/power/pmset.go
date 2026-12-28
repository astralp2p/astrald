package power

import (
	"regexp"
	"strconv"
	"strings"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
)

// pmsetBattery matches the level and the state of the internal battery.
//
// note: the state ends at the first semicolon, so "AC attached; not charging"
// reads "AC attached".
var pmsetBattery = regexp.MustCompile(`(?m)^\s*-InternalBattery.*?(\d{1,3})%; ([^;]+);`)

// parsePmset returns the power state in the output of `pmset -g batt`.
func parsePmset(out string) State {
	s := State{Source: sysapi.SourceUnknown}
	switch {
	case strings.Contains(out, "'AC Power'"):
		s.Source = sysapi.SourceExternal
	case strings.Contains(out, "'Battery Power'"):
		s.Source = sysapi.SourceBattery
	}

	match := pmsetBattery.FindStringSubmatch(out)
	if match == nil {
		return s
	}
	level, _ := strconv.Atoi(match[1])
	s.HasBattery = true
	s.Battery = sysapi.Battery{Level: astral.Uint8(min(level, 100)), State: astral.String8(pmsetState(match[2]))}
	return s
}

// pmsetState maps a state pmset prints to a Battery.State.
func pmsetState(state string) string {
	switch state {
	case "charging", "finishing charge":
		return sysapi.BatteryCharging
	case "discharging":
		return sysapi.BatteryDischarging
	case "charged":
		return sysapi.BatteryFull
	case "AC attached", "not charging":
		return sysapi.BatteryNotCharging
	}
	return sysapi.BatteryUnknown
}
