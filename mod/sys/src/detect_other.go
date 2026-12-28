//go:build !linux && !(darwin && !ios)

package sys

import sysapi "github.com/astralp2p/astral-go/api/sys"

// detectSystem knows neither fact on this operating system.
func detectSystem() (osVersion string, memoryTotal uint64) { return "", 0 }

// detectPower does not know the power state on this operating system.
func detectPower() power { return power{source: sysapi.SourceUnknown} }
