package sys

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

// onlyLevelDiffers reports whether f and o differ in the battery level alone.
func (f facts) onlyLevelDiffers(o facts) bool {
	if f == o {
		return false
	}
	f.power.Battery.Level = o.power.Battery.Level
	return f == o
}

// bundle returns the attachments of the sys offering, in the order of
// .ai/system/protocols/sys/README.md.
func (f facts) bundle() *astral.Bundle {
	list := []astral.Object{
		&sysapi.DeviceClass{Class: astral.String8(core.BuildDeviceClass())},
		&sysapi.DeviceOS{OS: astral.String8(runtime.GOOS)},
		&sysapi.DeviceArch{Arch: astral.String8(runtime.GOARCH)},
	}
	if f.osVersion != "" {
		list = append(list, &sysapi.OSVersion{Version: astral.String8(f.osVersion)})
	}
	list = append(list,
		&sysapi.Hardware{
			CPUCores:    astral.Uint16(min(runtime.NumCPU(), math.MaxUint16)),
			MemoryTotal: astral.Uint64(f.memoryTotal),
		},
		&sysapi.PowerSource{Source: astral.String8(f.power.Source)},
	)
	if f.power.HasBattery {
		battery := f.power.Battery
		list = append(list, &battery)
	}
	list = append(list, &sysapi.AstraldVersion{Version: astral.String8(core.BuildVersion())})

	b := astral.NewBundle()
	_ = b.Append(list...)
	return b
}
