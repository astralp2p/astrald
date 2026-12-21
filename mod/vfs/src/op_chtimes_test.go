package vfs

import (
	"errors"
	"testing"
	"time"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
)

func TestChtimesSetsTheTimeOfFilesAndFolders(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	dir := addFolder(t, mod, vol, vol.RootID, "d")
	addFile(t, mod, vol, dir.ID, "f", "x")
	if err := mod.db.setEntryTime(vol.RootID, testModTime); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.folderObjectID(vol.Identity, vol.RootID); err != nil {
		t.Fatal(err)
	}

	when := time.Date(2030, 1, 2, 3, 4, 5, 6, time.UTC)
	for _, path := range []string{"/d/f", "/d"} {
		answer := changeTestCall(t, mod.OpChtimes, vol, map[string]any{"path": path, "time": when.Format(time.RFC3339Nano)})
		entry := changeTestEntry(t, answer)
		if entry.ModTime.Time().UnixNano() != when.UnixNano() {
			t.Errorf("%s: time %v, want %v", path, entry.ModTime, when)
		}
		if got := changeTestMustFind(t, mod, vol, path).ModTime; got != when.UnixNano() {
			t.Errorf("%s: stored time %d", path, got)
		}
		stat := changeTestEntry(t, changeTestCall(t, mod.OpStat, vol, map[string]any{"path": path}))
		if stat.ModTime.Time().UnixNano() != when.UnixNano() {
			t.Errorf("%s: stat time %v, want %v", path, stat.ModTime, when)
		}
	}

	if got := changeTestMustFind(t, mod, vol, "/"); got.ModTime != testModTime || got.ObjectID != nil {
		t.Errorf("root: time %d, cached ID %v; want the old time and a cleared ID", got.ModTime, got.ObjectID)
	}

	changeTestCheckRecompute(t, mod, vol)
}

func TestChtimesNeedsATime(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	addFile(t, mod, vol, vol.RootID, "f", "x")

	// note: the time is required, so the router answers the missing argument before the op runs
	answer := changeTestCall(t, mod.OpChtimes, vol, map[string]any{"path": "/f"})
	changeTestErr(t, answer, errors.New("argument required: time"))

	if got := changeTestMustFind(t, mod, vol, "/f").ModTime; got != testModTime {
		t.Errorf("chtimes without a time set the time to %d", got)
	}
}

func TestChtimesRefusals(t *testing.T) {
	mod, vol, _ := changeTestModule(t)
	addFile(t, mod, vol, vol.RootID, "f", "x")
	when := "2030-01-02T03:04:05Z"

	changeTestErr(t, changeTestCall(t, mod.OpChtimes, vol, map[string]any{"path": "/", "time": when}), vfsapi.ErrInvalidPath)
	changeTestErr(t, changeTestCall(t, mod.OpChtimes, vol, map[string]any{"path": "/missing", "time": when}), vfsapi.ErrNotFound)

	for _, bad := range []string{"1960-01-01T00:00:00Z", "2300-01-01T00:00:00Z"} {
		answer := changeTestCall(t, mod.OpChtimes, vol, map[string]any{"path": "/f", "time": bad})
		changeTestErr(t, answer, vfsapi.ErrInvalidTime)
	}

	if changeTestFind(t, mod, vol, "/missing") != nil {
		t.Error("chtimes created an entry")
	}
	if got := changeTestMustFind(t, mod, vol, "/f").ModTime; got != testModTime {
		t.Errorf("a refused chtimes set the time to %d", got)
	}
}
