// Package power reads where the device draws power and the battery it has. Read
// is the entry point; each operating system has its own.
package power

import sysapi "github.com/astralp2p/astral-go/api/sys"

// State is the power state of the device. Battery is zero without a battery.
//
// why no pointer: two equal states compare equal.
type State struct {
	Source     string // one of the sysapi.Source constants
	HasBattery bool
	Battery    sysapi.Battery
}
