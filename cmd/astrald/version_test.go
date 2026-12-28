package main

import (
	"os"
	"testing"

	"github.com/astralp2p/astrald/core"
)

func TestPrintVersionPrintsTheBuildVersion(t *testing.T) {
	prev := core.Version
	t.Cleanup(func() { core.Version = prev })
	core.Version = "v0-alpha1-1749-g18bdb38e"

	var code int
	stdout := captureOutput(t, &os.Stdout, func() { code = printVersion() })

	if code != 0 || stdout != "v0-alpha1-1749-g18bdb38e\n" {
		t.Fatalf("printVersion = (%d, %q), want (0, %q)", code, stdout, "v0-alpha1-1749-g18bdb38e\n")
	}
}
