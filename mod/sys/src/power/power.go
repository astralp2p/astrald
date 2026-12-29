// Package power owns the power state of the device: where the device draws power
// and the battery it has. Read, one per operating system, detects the state. A
// Meter decides what of it the sys service offers, and when.
package power

import (
	"cmp"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
)

// levelStep is the step the offered battery level is rounded down to.
const levelStep = 5

// State is the power state of the device.
//
// why no pointer: two equal states compare equal.
// note: a battery is never zero; one in no known state is in sysapi.BatteryUnknown.
type State struct {
	Source  string         // one of the sysapi.Source constants
	Battery sysapi.Battery // zero: the device has none
}

// Report is the power state a host platform reports. The node detects a field
// that is not reported.
type Report struct {
	Source  string          // "": not reported
	Battery *sysapi.Battery // nil: not reported; zero: the device has none
}

// over returns the state to offer: the reported fields, else the detected ones,
// with the battery level in steps.
func (r Report) over(detected State) State {
	s := State{Source: cmp.Or(r.Source, detected.Source), Battery: detected.Battery}
	if r.Battery != nil {
		s.Battery = *r.Battery
	}
	s.Battery.Level = s.Battery.Level / levelStep * levelStep
	return s
}

// onlyLevelDiffers reports whether s and o differ in the battery level alone.
func (s State) onlyLevelDiffers(o State) bool {
	if s == o {
		return false
	}
	s.Battery.Level = o.Battery.Level
	return s == o
}

// HasBattery reports whether the device has a battery.
func (s State) HasBattery() bool { return s.Battery != (sysapi.Battery{}) }

// Attachments returns the attachments of the sys offering that describe s.
func (s State) Attachments() []astral.Object {
	list := []astral.Object{&sysapi.PowerSource{Source: astral.String8(s.Source)}}
	if s.HasBattery() {
		list = append(list, &s.Battery)
	}
	return list
}
