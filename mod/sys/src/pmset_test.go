package sys

import (
	"testing"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
)

func TestParsePmset(t *testing.T) {
	battery := func(source string, level astral.Uint8, state astral.String8) power {
		return power{source: source, hasBattery: true, battery: sysapi.Battery{Level: level, State: state}}
	}
	const line = " -InternalBattery-0 (id=4653155)\t"
	for name, c := range map[string]struct {
		out  string
		want power
	}{
		"charging":     {"Now drawing from 'AC Power'\n" + line + "83%; charging; 0:42 remaining present: true\n", battery("external", 83, "charging")},
		"discharging":  {"Now drawing from 'Battery Power'\n" + line + "61%; discharging; 4:10 remaining present: true\n", battery("battery", 61, "discharging")},
		"charged":      {"Now drawing from 'AC Power'\n" + line + "100%; charged; 0:00 remaining present: true\n", battery("external", 100, "full")},
		"not charging": {"Now drawing from 'AC Power'\n" + line + "80%; AC attached; not charging present: true\n", battery("external", 80, "not_charging")},
		"no battery":   {"Now drawing from 'AC Power'\n", power{source: "external"}},
		"no output":    {"", power{source: "unknown"}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := parsePmset(c.out); got != c.want {
				t.Fatalf("got %+v; want %+v", got, c.want)
			}
		})
	}
}
