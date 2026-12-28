package device

import (
	"math"
	"runtime"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/sys/src/power"
)

// facts holds the device facts that are read at run time. Two equal facts make
// equal offerings: the other facts belong to the build and the process.
type facts struct {
	osVersion   string // "": not known
	memoryTotal uint64 // 0: not known
	power       power.State
}

// bundle returns the attachments of the sys offering, in the order of
// .ai/system/protocols/sys/README.md.
func (f facts) bundle() *astral.Bundle {
	list := []astral.Object{
		&sysapi.DeviceClass{Class: astral.String8(core.BuildDeviceClass())},
		&sysapi.DeviceOS{OS: astral.String8(runtime.GOOS)},
		&sysapi.DeviceArch{Arch: astral.String8(runtime.GOARCH)},
	}
	// note: a string8 holds 255 bytes; a longer one would fail the whole offering.
	if f.osVersion != "" && len(f.osVersion) <= math.MaxUint8 {
		list = append(list, &sysapi.OSVersion{Version: astral.String8(f.osVersion)})
	}
	list = append(list, &sysapi.Hardware{
		CPUCores:    astral.Uint16(min(runtime.NumCPU(), math.MaxUint16)),
		MemoryTotal: astral.Uint64(f.memoryTotal),
	})
	list = append(list, f.power.Attachments()...)
	list = append(list, &sysapi.AstraldVersion{Version: astral.String8(core.BuildVersion())})

	b := astral.NewBundle()
	_ = b.Append(list...)
	return b
}
