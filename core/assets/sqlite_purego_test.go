//go:build !sqlite_native

package assets

import (
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"
)

func TestDBDSNPureGo(t *testing.T) {
	const want = "/tmp/a b/x.db?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)"

	if got, err := dbDSN("/tmp/a b/x.db"); err != nil || got != want {
		t.Fatalf("dbDSN = (%q, %v), want (%q, nil)", got, err, want)
	}
}

// note: the earlier pure-Go driver read the message of a failed open from a
// nil handle, so every open failure read "out of memory".
func TestOpenFailureCarriesSQLiteMessage(t *testing.T) {
	cases := []struct {
		name string
		open func() error
		want string
	}{
		{
			name: "uri with an authority",
			open: func() error {
				_, err := gorm.Open(dbOpen("file://relnode/data/astrald.db"), &gorm.Config{})
				return err
			},
			want: "invalid uri authority",
		},
		{
			name: "missing directory",
			open: func() error {
				_, err := openFileDatabase(filepath.Join(t.TempDir(), "missing", "x.db"), &gorm.Config{})
				return err
			},
			want: "unable to open database file",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.open()
			if err == nil {
				t.Fatal("open succeeded, want an error")
			}
			if msg := err.Error(); !strings.Contains(msg, c.want) || strings.Contains(msg, "out of memory") {
				t.Fatalf("open error = %q, want SQLite's %q and no \"out of memory\"", msg, c.want)
			}
		})
	}
}

func TestPureGoDSNAddsDriverDefaults(t *testing.T) {
	cases := []struct{ dsn, want string }{
		{":memory:", ":memory:?_time_format=sqlite&_pragma=busy_timeout(5000)"},
		{"file::memory:?cache=shared", "file::memory:?cache=shared&_time_format=sqlite&_pragma=busy_timeout(5000)"},
		{"/x.db?_pragma=busy_timeout(10000)", "/x.db?_pragma=busy_timeout(10000)&_time_format=sqlite"},
	}

	for _, c := range cases {
		if got := pureGoDSN(c.dsn); got != c.want {
			t.Errorf("pureGoDSN(%q) = %q, want %q", c.dsn, got, c.want)
		}
	}
}
