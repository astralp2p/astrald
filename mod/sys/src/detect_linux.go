package sys

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
)

// note: Android builds this file too. Its sandbox hides most of these files, so a
// file that cannot be read means a fact that is not known, never an error.

// detectSystem returns the release of the operating system and the total memory.
func detectSystem() (osVersion string, memoryTotal uint64) {
	return readOSRelease("/etc/os-release"), readMemTotal("/proc/meminfo")
}

// detectPower returns the present power state of the device.
func detectPower() power {
	return readPowerSupplies("/sys/class/power_supply")
}

// readOSRelease returns PRETTY_NAME of the os-release file at path, or "".
func readOSRelease(path string) string {
	value, _ := findLine(path, "PRETTY_NAME=")
	return strings.Trim(value, `"'`)
}

// readMemTotal returns MemTotal of the meminfo file at path in bytes, or 0.
func readMemTotal(path string) uint64 {
	value, _ := findLine(path, "MemTotal:")
	kib, err := strconv.ParseUint(strings.TrimSpace(strings.TrimSuffix(value, "kB")), 10, 64)
	if err != nil {
		return 0
	}
	return kib * 1024
}

// findLine returns what follows prefix on the first line of the file that has it.
func findLine(path, prefix string) (value string, found bool) {
	file, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer file.Close()

	lines := bufio.NewScanner(file)
	for lines.Scan() {
		if value, found = strings.CutPrefix(lines.Text(), prefix); found {
			return strings.TrimSpace(value), true
		}
	}
	return "", false
}

// supply is the directory of one power supply in sysfs.
type supply string

// read returns the attribute name of the supply, or "".
func (s supply) read(name string) string {
	data, err := os.ReadFile(filepath.Join(string(s), name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// cell is one battery of the device.
type cell struct {
	level  float64 // percent
	energy float64 // µWh when full; 0: not known
	state  string
}

// cell returns the battery the supply describes, or false when none is present.
func (s supply) cell() (cell, bool) {
	level, err := strconv.ParseFloat(s.read("capacity"), 64)
	if err != nil || s.read("present") == "0" {
		return cell{}, false
	}
	energy, _ := strconv.ParseFloat(s.read("energy_full"), 64)
	return cell{level: level, energy: energy, state: batteryState(s.read("status"))}, true
}

// batteryState maps the status of a sysfs battery to a Battery.State.
func batteryState(status string) string {
	switch status {
	case "Charging":
		return sysapi.BatteryCharging
	case "Discharging":
		return sysapi.BatteryDischarging
	case "Full":
		return sysapi.BatteryFull
	case "Not charging":
		return sysapi.BatteryNotCharging
	}
	return sysapi.BatteryUnknown
}

// readPowerSupplies returns the power state the supplies in dir describe.
func readPowerSupplies(dir string) power {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return power{source: sysapi.SourceUnknown}
	}

	var cells []cell
	var online, unreadable bool
	for _, entry := range entries {
		s := supply(filepath.Join(dir, entry.Name()))
		// why: scope Device marks the battery of a peripheral, such as a mouse.
		if s.read("scope") == "Device" {
			continue
		}
		switch s.read("type") {
		case "Mains", "USB":
			online = online || s.read("online") == "1"
		case "Battery":
			if c, ok := s.cell(); ok {
				cells = append(cells, c)
			}
		case "":
			unreadable = true
		}
	}

	if len(cells) == 0 {
		if unreadable && !online {
			return power{source: sysapi.SourceUnknown}
		}
		return power{source: sysapi.SourceExternal}
	}
	battery := combineCells(cells)
	// why: a board without a Mains or USB supply shows external power only here.
	if online || battery.State == sysapi.BatteryCharging {
		return power{source: sysapi.SourceExternal, hasBattery: true, battery: battery}
	}
	return power{source: sysapi.SourceBattery, hasBattery: true, battery: battery}
}

// combineCells returns the one battery the cells make up: the average level,
// weighted by energy when every cell has it, and charging when any cell charges,
// else the state of the first cell.
func combineCells(cells []cell) sysapi.Battery {
	state := cells[0].state
	weighted := true
	for _, c := range cells {
		weighted = weighted && c.energy > 0
		if c.state == sysapi.BatteryCharging {
			state = c.state
		}
	}

	var sum, weights float64
	for _, c := range cells {
		weight := 1.0
		if weighted {
			weight = c.energy
		}
		sum += c.level * weight
		weights += weight
	}
	level := min(max(sum/weights, 0), 100)
	return sysapi.Battery{Level: astral.Uint8(level), State: astral.String8(state)}
}
