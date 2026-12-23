package vfs

import (
	"strings"
	"testing"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// volumesExpectClosed requires the answer to end without another object.
func volumesExpectClosed(t *testing.T, c *manageCaller) {
	t.Helper()

	obj, err := c.next(t)
	if err == nil {
		t.Fatalf("received %v after the error, want the answer closed", obj)
	}
}

// A volume list that cannot be read is answered as one error object. No EOS follows.
func TestVolumesAnswersErrorWhenListFails(t *testing.T) {
	f := newManageFixture(t)
	createVFS(t, f.mod, astral.GenerateIdentity())

	if err := f.mod.db.Exec("DROP TABLE vfs__volumes").Error; err != nil {
		t.Fatalf("drop volumes: %v", err)
	}

	c := manageOpen(t, f.mod.OpVolumes, f.mod.identity, "vfs.volumes", "")

	e := manageExpect[astral.Error](t, c)
	if !strings.Contains(e.Error(), "vfs__volumes") {
		t.Errorf("answered error %q, want the failed table vfs__volumes named", e.Error())
	}

	volumesExpectClosed(t, c)
}

// A VFS whose root row is gone is answered as ErrNotFound. No Info and no EOS follow, not even for the VFSes
// after it.
func TestVolumesAnswersErrorWhenRootRowIsGone(t *testing.T) {
	f := newManageFixture(t)

	broken := createVFS(t, f.mod, astral.GenerateIdentity())
	createVFS(t, f.mod, astral.GenerateIdentity())

	if err := f.mod.db.Exec("DELETE FROM vfs__entries WHERE id = ?", broken.RootID).Error; err != nil {
		t.Fatalf("delete root: %v", err)
	}

	c := manageOpen(t, f.mod.OpVolumes, f.mod.identity, "vfs.volumes", "")

	manageExpectError(t, c, vfsapi.ErrNotFound)
	volumesExpectClosed(t, c)
}

// A VFS that failed does not hide the VFSes listed before it.
func TestVolumesStreamsInfoBeforeTheFailingVFS(t *testing.T) {
	f := newManageFixture(t)

	first := astral.GenerateIdentity()
	createVFS(t, f.mod, first)
	broken := createVFS(t, f.mod, astral.GenerateIdentity())

	if err := f.mod.db.Exec("DELETE FROM vfs__entries WHERE id = ?", broken.RootID).Error; err != nil {
		t.Fatalf("delete root: %v", err)
	}

	c := manageOpen(t, f.mod.OpVolumes, f.mod.identity, "vfs.volumes", "")

	info := manageExpect[*vfsapi.Info](t, c)
	if !info.VFS.IsEqual(first) {
		t.Errorf("first info is of %v, want %v", info.VFS, first)
	}

	manageExpectError(t, c, vfsapi.ErrNotFound)
	volumesExpectClosed(t, c)
}
