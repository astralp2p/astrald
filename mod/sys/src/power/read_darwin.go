//go:build darwin && !ios

package power

import (
	"context"
	"os/exec"
	"time"

	sysapi "github.com/astralp2p/astral-go/api/sys"
)

// pmsetTimeout bounds one run of pmset.
const pmsetTimeout = 5 * time.Second

// Read returns the present power state of the device.
func Read() State {
	ctx, cancel := context.WithTimeout(context.Background(), pmsetTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "/usr/bin/pmset", "-g", "batt").Output()
	if err != nil {
		return State{Source: sysapi.SourceUnknown}
	}
	return parsePmset(string(out))
}
