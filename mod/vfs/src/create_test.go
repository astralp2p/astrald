package vfs

import (
	"errors"
	"testing"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	"gorm.io/gorm"
)

func TestCreateVFSDefaults(t *testing.T) {
	mod := testModule(t)
	id := astral.GenerateIdentity()

	vol := createVFS(t, mod, id)

	if vol.byteLimit() != 1<<30 {
		t.Errorf("byte limit = %d, want 1 GiB", vol.byteLimit())
	}
	if vol.inodeLimit() != 1_000_000 {
		t.Errorf("inode limit = %d, want 1,000,000", vol.inodeLimit())
	}
	if !vol.Identity.IsEqual(id) || vol.Name != defaultName {
		t.Errorf("VFS = %v %q, want %v %q", vol.Identity, vol.Name, id, defaultName)
	}

	root, err := mod.db.findEntry(vol.RootID)
	if err != nil || !root.isRoot() || root.VolumeID != vol.ID {
		t.Fatalf("root = %+v, %v", root, err)
	}
}

func TestCreateVFSUsesConfiguredLimits(t *testing.T) {
	mod := testModule(t)
	mod.config = Config{ByteLimit: 7, InodeLimit: 3}

	vol := createVFS(t, mod, astral.GenerateIdentity())
	if vol.byteLimit() != 7 || vol.inodeLimit() != 3 {
		t.Fatalf("limits = %d, %d, want 7, 3", vol.byteLimit(), vol.inodeLimit())
	}

	mod.config = Config{} // 0 means no limit
	vol = createVFS(t, mod, astral.GenerateIdentity())
	if vol.byteLimit() != 0 || vol.inodeLimit() != 0 {
		t.Fatalf("limits = %d, %d, want 0, 0", vol.byteLimit(), vol.inodeLimit())
	}
}

func TestCreateVFSIsIdempotent(t *testing.T) {
	mod := testModule(t)
	id := astral.GenerateIdentity()

	first := createVFS(t, mod, id)
	file := addFile(t, mod, first, first.RootID, "keep", "x")

	// a changed default does not touch an existing VFS
	mod.config = Config{ByteLimit: 1, InodeLimit: 1}

	second := createVFS(t, mod, id)
	if second.ID != first.ID || second.RootID != first.RootID || second.ByteLimit != first.ByteLimit || second.InodeLimit != first.InodeLimit {
		t.Fatalf("second create changed the volume: %+v, was %+v", second, first)
	}
	if _, err := mod.db.findEntry(file.ID); err != nil {
		t.Fatalf("second create lost an entry: %v", err)
	}

	var volumes, roots int64
	mod.db.Model(&dbVolume{}).Count(&volumes)
	mod.db.Model(&dbEntry{}).Where("id = parent_id").Count(&roots)
	if volumes != 1 || roots != 1 {
		t.Fatalf("%d volumes and %d roots, want 1 and 1", volumes, roots)
	}
}

func TestCreateVFSRefusesTheZeroIdentity(t *testing.T) {
	mod := testModule(t)

	for _, id := range []*astral.Identity{nil, {}} {
		if err := mod.CreateVFS(id, defaultName); !errors.Is(err, vfsapi.ErrNotPermitted) {
			t.Errorf("CreateVFS(%v, defaultName) = %v, want not permitted", id, err)
		}
	}

	var n int64
	mod.db.Model(&dbVolume{}).Count(&n)
	if n != 0 {
		t.Fatalf("%d volumes after refused creates", n)
	}
}

func TestCreateVFSAcceptsTheNode(t *testing.T) {
	mod := testModule(t)

	if err := mod.CreateVFS(mod.identity, defaultName); err != nil {
		t.Fatalf("CreateVFS(node, defaultName) = %v, want nil", err)
	}
	if _, err := mod.db.findVolume(mod.identity, defaultName); err != nil {
		t.Fatalf("no VFS exists for the node: %v", err)
	}
}

func TestCreateVFSConcurrent(t *testing.T) {
	mod := testModule(t)
	id := astral.GenerateIdentity()

	errs := make(chan error, 8)
	for i := 0; i < cap(errs); i++ {
		go func() { errs <- mod.CreateVFS(id, defaultName) }()
	}
	for i := 0; i < cap(errs); i++ {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent CreateVFS: %v", err)
		}
	}

	var n int64
	mod.db.Model(&dbVolume{}).Count(&n)
	if n != 1 {
		t.Fatalf("%d volumes, want 1", n)
	}
}

func TestLimitColumnClamps(t *testing.T) {
	if got := limitColumn(1<<64 - 1); got != 1<<63-1 {
		t.Fatalf("limitColumn(max) = %d", got)
	}

	mod := testModule(t)
	if _, err := mod.db.createVolume(astral.GenerateIdentity(), defaultName, 1<<64-1, 5); err != nil {
		t.Fatalf("createVolume with a huge limit: %v", err)
	}
}

// TestLoadCreatesTheNodeVFS: Load creates the VFS of the node, so it exists before any module runs.
func TestLoadCreatesTheNodeVFS(t *testing.T) {
	gdb, err := gorm.Open(assets.SQLiteDialector(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	node := astral.GenerateIdentity()
	l := log.New(node)
	l.SetFilter(func(*log.Entry) bool { return false })

	loaded, err := Loader{}.Load(authzNode{id: node}, authzAssets{db: gdb}, l)
	if err != nil {
		t.Fatalf("Load = %v, want nil", err)
	}
	mod := loaded.(*Module)

	vol, err := mod.db.findVolume(node, defaultName)
	if err != nil {
		t.Fatalf("findVolume(node, defaultName) = %v, want the node's VFS", err)
	}
	if vol.byteLimit() != defaultConfig.ByteLimit || vol.inodeLimit() != defaultConfig.InodeLimit {
		t.Errorf("node VFS limits = %v/%v, want the defaults", vol.byteLimit(), vol.inodeLimit())
	}
}
