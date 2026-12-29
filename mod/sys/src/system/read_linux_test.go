package system

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadSystemFiles(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{
		"os-release": "NAME=\"Ubuntu\"\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\nID=ubuntu\n",
		"meminfo":    "MemTotal:       16384000 kB\nMemFree:          812312 kB\n",
		"garbage":    "MemTotal: lots\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := readOSRelease(filepath.Join(root, "os-release")); got != "Ubuntu 24.04.1 LTS" {
		t.Errorf("os version %q", got)
	}
	if got := readMemTotal(filepath.Join(root, "meminfo")); got != 16384000*1024 {
		t.Errorf("memory %v", got)
	}
	if got := readMemTotal(filepath.Join(root, "garbage")); got != 0 {
		t.Errorf("memory of an unparsable file %v; want 0", got)
	}
	if got := readOSRelease(filepath.Join(root, "missing")); got != "" {
		t.Errorf("os version of a missing file %q; want none", got)
	}
	if got := readMemTotal(filepath.Join(root, "missing")); got != 0 {
		t.Errorf("memory of a missing file %v; want 0", got)
	}
}
