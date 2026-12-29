package core

// DeviceClass is the class of device a distribution builds astrald for, stamped
// at link time:
//
//	go build -ldflags "-X github.com/astralp2p/astrald/core.DeviceClass=<class>"
//
// It is empty in an unstamped build; BuildDeviceClass returns the class of either.
// The classes are in .ai/system/protocols/sys/types/mod.sys.device_class.md.
//
// why: a var, because -X sets package-level string variables only.
var DeviceClass string

// BuildDeviceClass returns the class of device the running astrald build is made
// for: the stamped DeviceClass, else "unknown".
func BuildDeviceClass() string {
	if DeviceClass == "" {
		return "unknown"
	}
	return DeviceClass
}
