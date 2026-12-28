//go:build darwin && !ios

package sys

import (
	"context"
	"os/exec"
	"time"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"golang.org/x/sys/unix"
)

// pmsetTimeout bounds one run of pmset.
const pmsetTimeout = 5 * time.Second

// detectSystem returns the release of the operating system and the total memory.
func detectSystem() (osVersion string, memoryTotal uint64) {
	if v, err := unix.Sysctl("kern.osproductversion"); err == nil && v != "" {
		osVersion = "macOS " + v
	}
	memoryTotal, _ = unix.SysctlUint64("hw.memsize")
	return osVersion, memoryTotal
}

// detectPower returns the present power state of the device.
func detectPower() power {
	ctx, cancel := context.WithTimeout(context.Background(), pmsetTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "/usr/bin/pmset", "-g", "batt").Output()
	if err != nil {
		return power{source: sysapi.SourceUnknown}
	}
	return parsePmset(string(out))
}
