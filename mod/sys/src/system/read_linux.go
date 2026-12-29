package system

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

// note: Android builds this file too. Its sandbox can hide these files, so a file
// that cannot be read means a fact that is not known, never an error.

// OSVersion returns the release of the operating system, or "" when it is not
// known.
func OSVersion() string { return readOSRelease("/etc/os-release") }

// MemoryTotal returns the total memory in bytes, or 0 when it is not known.
func MemoryTotal() uint64 { return readMemTotal("/proc/meminfo") }

// readOSRelease returns PRETTY_NAME of the os-release file at path, or "".
func readOSRelease(path string) string {
	value, _ := findLine(path, "PRETTY_NAME=")
	return strings.Trim(value, `"'`)
}

// readMemTotal returns MemTotal of the meminfo file at path in bytes, or 0.
func readMemTotal(path string) uint64 {
	value, _ := findLine(path, "MemTotal:")
	kib, err := strconv.ParseUint(strings.TrimSpace(strings.TrimSuffix(value, "kB")), 10, 64)
	if err != nil {
		return 0
	}
	return kib * 1024
}

// findLine returns what follows prefix on the first line of the file that has it.
func findLine(path, prefix string) (value string, found bool) {
	file, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer file.Close()

	lines := bufio.NewScanner(file)
	for lines.Scan() {
		if value, found = strings.CutPrefix(lines.Text(), prefix); found {
			return strings.TrimSpace(value), true
		}
	}
	return "", false
}
