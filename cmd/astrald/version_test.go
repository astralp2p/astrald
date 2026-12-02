package main

import (
	"os"
	_debug "runtime/debug"
	"testing"
)

func TestPrintVersionWithoutVCSInfo(t *testing.T) {
	// why: a vcs.revision setting makes printVersion call os.Exit, which would end the test binary
	if info, ok := _debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				t.Skip("test binary carries vcs.revision")
			}
		}
	}

	var code int
	stdout := runCaptureOutput(t, &os.Stdout, func() { code = printVersion() })

	if code != 0 || stdout != "no version info available\n" {
		t.Fatalf("printVersion = (%d, %q), want (0, %q)", code, stdout, "no version info available\n")
	}
}
