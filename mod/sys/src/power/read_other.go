//go:build !linux && !(darwin && !ios)

package power

import sysapi "github.com/astralp2p/astral-go/api/sys"

// Read does not know the power state on this operating system.
func Read() State { return State{Source: sysapi.SourceUnknown} }
