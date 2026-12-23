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

// TestCreateVFSDefaults: a new VFS stores no limits; its identity follows the config's limits, 1 GiB, 1,000,000
// inodes and 16 VFSes.
func TestCreateVFSDefaults(t *testing.T) {
	mod := testModule(t)
	id := astral.GenerateIdentity()

	vol := createVFS(t, mod, id)

	if got := limitsOf(t, mod, id); got != (identityLimits{Bytes: 1 << 30, Inodes: 1_000_000, VFSes: 16}) {
		t.Errorf("limits of the identity = %+v, want 1 GiB, 1,000,000 and 16", got)
	}
	var rows int64
	mod.db.Model(&dbIdentityLimit{}).Count(&rows)
	if rows != 0 {
		t.Errorf("creating a VFS stored %d rows of limits, want none", rows)
	}
	if !vol.Identity.IsEqual(id) || vol.Name != defaultName {
		t.Errorf("VFS = %v %q, want %v %q", vol.Identity, vol.Name, id, defaultName)
	}

	root, err := mod.db.findEntry(vol.RootID)
	if err != nil || !root.isRoot() || root.VolumeID != vol.ID {
		t.Fatalf("root = %+v, %v", root, err)
	}
}

// TestCreateVFSFollowsTheConfiguredLimits: the identity of a new VFS has the config's limits, read when they are
// checked, so a changed config holds for a VFS made before it.
func TestCreateVFSFollowsTheConfiguredLimits(t *testing.T) {
	mod := testModule(t)
	mod.config = Config{ByteLimit: 7, InodeLimit: 3, VFSLimit: 2}

	id := astral.GenerateIdentity()
	createVFS(t, mod, id)
	if got := limitsOf(t, mod, id); got != (identityLimits{Bytes: 7, Inodes: 3, VFSes: 2}) {
		t.Fatalf("limits = %+v, want 7, 3, 2", got)
	}

	mod.config = Config{} // 0 means no limit
	if got := limitsOf(t, mod, id); got != (identityLimits{}) {
		t.Fatalf("limits = %+v, want none", got)
	}
}

func TestCreateVFSIsIdempotent(t *testing.T) {
	mod := testModule(t)
	id := astral.GenerateIdentity()

	first := createVFS(t, mod, id)
	file := addFile(t, mod, first, first.RootID, "keep", "x")

	// a VFS limit reached does not refuse a VFS that exists
	mod.config = Config{ByteLimit: 1, InodeLimit: 1, VFSLimit: 1}

	second := createVFS(t, mod, id)
	if second.ID != first.ID || second.RootID != first.RootID || second.Name != first.Name {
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
	id, huge := astral.GenerateIdentity(), uint64(1<<64-1)
	if err := mod.db.setIdentityLimits(id, limitUpdate{Bytes: &huge}); err != nil {
		t.Fatalf("setIdentityLimits with a huge limit: %v", err)
	}
	if got := limitsOf(t, mod, id); got.Bytes != 1<<63-1 {
		t.Fatalf("a huge limit is stored as %d, want %d", got.Bytes, int64(1<<63-1))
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
	if vol.Name != defaultName {
		t.Errorf("the node's VFS is named %q, want %q", vol.Name, defaultName)
	}
	if got := limitsOf(t, mod, node); got != defaultConfig.identityLimits() {
		t.Errorf("node limits = %+v, want the defaults", got)
	}
}
