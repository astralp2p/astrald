package sys

import (
	"os"
	"path/filepath"
	"testing"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
)

// writeFiles writes files, keyed by path under a fresh directory, and returns it.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestReadSystemFiles(t *testing.T) {
	root := writeFiles(t, map[string]string{
		"os-release": "NAME=\"Ubuntu\"\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\nID=ubuntu\n",
		"meminfo":    "MemTotal:       16384000 kB\nMemFree:          812312 kB\n",
		"garbage":    "MemTotal: lots\n",
	})
	if got := readOSRelease(filepath.Join(root, "os-release")); got != "Ubuntu 24.04.1 LTS" {
		t.Errorf("os version %q", got)
	}
	if got := readMemTotal(filepath.Join(root, "meminfo")); got != 16384000*1024 {
		t.Errorf("memory %v", got)
	}
	if got := readMemTotal(filepath.Join(root, "garbage")); got != 0 {
		t.Errorf("memory of an unparsable file %v; want 0", got)
	}
	if got := readOSRelease(filepath.Join(root, "missing")); got != "" {
		t.Errorf("os version of a missing file %q; want none", got)
	}
	if got := readMemTotal(filepath.Join(root, "missing")); got != 0 {
		t.Errorf("memory of a missing file %v; want 0", got)
	}
}

func TestReadPowerSupplies(t *testing.T) {
	battery := func(source string, level astral.Uint8, state astral.String8) power {
		return power{source: source, hasBattery: true, battery: sysapi.Battery{Level: level, State: state}}
	}
	cases := map[string]struct {
		files map[string]string
		want  power
	}{
		"server without supplies": {nil, power{source: "external"}},
		"desktop with a mouse": {map[string]string{
			"hidpp_battery_0/type": "Battery\n", "hidpp_battery_0/scope": "Device\n", "hidpp_battery_0/capacity": "40\n",
		}, power{source: "external"}},
		"laptop on mains": {map[string]string{
			"AC/type": "Mains\n", "AC/online": "1\n",
			"BAT0/type": "Battery\n", "BAT0/present": "1\n", "BAT0/capacity": "83\n", "BAT0/status": "Charging\n",
		}, battery("external", 83, "charging")},
		"laptop on battery": {map[string]string{
			"AC/type": "Mains\n", "AC/online": "0\n",
			"BAT0/type": "Battery\n", "BAT0/present": "1\n", "BAT0/capacity": "83\n", "BAT0/status": "Discharging\n",
		}, battery("battery", 83, "discharging")},
		"empty battery slot": {map[string]string{
			"AC/type": "Mains\n", "AC/online": "1\n",
			"BAT0/type": "Battery\n", "BAT0/present": "0\n", "BAT0/capacity": "0\n",
		}, power{source: "external"}},
		"charging with no mains supply": {map[string]string{
			"battery/type": "Battery\n", "battery/capacity": "50\n", "battery/status": "Charging\n",
		}, battery("external", 50, "charging")},
		"two batteries weighted by energy": {map[string]string{
			"BAT0/type": "Battery\n", "BAT0/capacity": "100\n", "BAT0/energy_full": "20000000\n", "BAT0/status": "Not charging\n",
			"BAT1/type": "Battery\n", "BAT1/capacity": "20\n", "BAT1/energy_full": "60000000\n", "BAT1/status": "Discharging\n",
		}, battery("battery", 40, "not_charging")},
		"two batteries, one without energy": {map[string]string{
			"BAT0/type": "Battery\n", "BAT0/capacity": "100\n", "BAT0/energy_full": "20000000\n", "BAT0/status": "Full\n",
			"BAT1/type": "Battery\n", "BAT1/capacity": "20\n", "BAT1/status": "Charging\n",
		}, battery("external", 60, "charging")},
		"supplies that cannot be read": {map[string]string{"battery/uevent": ""}, power{source: "unknown"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := readPowerSupplies(writeFiles(t, c.files)); got != c.want {
				t.Fatalf("got %+v; want %+v", got, c.want)
			}
		})
	}
	if got := readPowerSupplies(filepath.Join(t.TempDir(), "missing")); got != (power{source: "unknown"}) {
		t.Fatalf("a missing directory: got %+v; want unknown", got)
	}
}
