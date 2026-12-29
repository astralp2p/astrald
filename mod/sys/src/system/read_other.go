//go:build !linux && !(darwin && !ios)

package system

// OSVersion does not know the release of this operating system.
func OSVersion() string { return "" }

// MemoryTotal does not know the total memory on this operating system.
func MemoryTotal() uint64 { return 0 }
