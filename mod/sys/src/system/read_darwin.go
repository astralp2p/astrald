//go:build darwin && !ios

package system

import "golang.org/x/sys/unix"

// OSVersion returns the release of the operating system, or "" when it is not
// known.
func OSVersion() string {
	version, err := unix.Sysctl("kern.osproductversion")
	if err != nil || version == "" {
		return ""
	}
	return "macOS " + version
}

// MemoryTotal returns the total memory in bytes, or 0 when it is not known.
func MemoryTotal() uint64 {
	total, _ := unix.SysctlUint64("hw.memsize")
	return total
}
