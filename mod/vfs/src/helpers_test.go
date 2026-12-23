package vfs

import (
	"crypto/sha256"
	"sync"
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/user"
	"gorm.io/gorm"
)

// testModule returns a module over an in-memory database with one connection, as the node has. A query on
// the module's database from inside a transaction would block here as it does on the node. The module runs on a
// fake clock and stores directories in a test repository; nothing runs in the background.
func testModule(t *testing.T) *Module {
	t.Helper()

	gdb, err := gorm.Open(assets.SQLiteDialector(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	mod := &Module{
		config:   defaultConfig,
		identity: astral.GenerateIdentity(),
		log:      log.New(nil),
		db:       &DB{gdb},
	}
	if err := mod.db.migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	mod.Auth = newFakeAuth(mod)

	setupDirTest(t, mod)

	return mod
}

// createVFS creates the default VFS of an identity and returns it.
func createVFS(t *testing.T, mod *Module, id *astral.Identity) *dbVolume {
	t.Helper()

	return createNamedVFS(t, mod, id, vfsapi.DefaultName)
}

// createNamedVFS creates the VFS of an identity named name and returns it.
func createNamedVFS(t *testing.T, mod *Module, id *astral.Identity, name string) *dbVolume {
	t.Helper()

	if err := mod.CreateVFS(id, name); err != nil {
		t.Fatalf("CreateVFS %v: %v", name, err)
	}

	vol, err := mod.db.findVolume(id, name)
	if err != nil {
		t.Fatalf("findVolume %v: %v", name, err)
	}

	return vol
}

// findDefault returns the default VFS of an identity.
func findDefault(t *testing.T, mod *Module, id *astral.Identity) *dbVolume {
	t.Helper()

	vol, err := mod.db.findVolume(id, vfsapi.DefaultName)
	if err != nil {
		t.Fatalf("findVolume: %v", err)
	}

	return vol
}

// contentID returns the ObjectID of content.
func contentID(content string) astral.ObjectID {
	return astral.ObjectID{Size: uint64(len(content)), Hash: sha256.Sum256([]byte(content))}
}

const testModTime int64 = 1700000000000000000

// testCreationTime is one hour before testModTime, the creation time of every vector.
const testCreationTime int64 = 1699996400000000000

// addFile inserts a file with the given content under a parent.
func addFile(t *testing.T, mod *Module, vol *dbVolume, parent int64, name, content string) *dbEntry {
	t.Helper()

	id := contentID(content)

	return insertEntry(t, mod, &dbEntry{VolumeID: vol.ID, ParentID: parent, Name: name, ObjectID: &id, ModTime: testModTime,
		CreationTime: testCreationTime,
	})
}

// addFolder inserts a folder with a cleared ObjectID under a parent.
func addFolder(t *testing.T, mod *Module, vol *dbVolume, parent int64, name string) *dbEntry {
	t.Helper()

	return insertEntry(t, mod, &dbEntry{
		VolumeID: vol.ID, ParentID: parent, Name: name, Flags: uint16(vfsapi.FlagFolder), ModTime: testModTime,
		CreationTime: testCreationTime,
	})
}

func insertEntry(t *testing.T, mod *Module, row *dbEntry) *dbEntry {
	t.Helper()

	if err := mod.db.Create(row).Error; err != nil {
		t.Fatalf("insert %q: %v", row.Name, err)
	}
	restoreUsage(t, mod, row.VolumeID)

	return row
}

// restoreUsage sets the stored usage of a VFS to its recount, for fixtures that insert rows past the changes.
func restoreUsage(t *testing.T, mod *Module, volID int64) {
	t.Helper()

	u := recountUsage(t, mod, volID)

	err := mod.db.Model(&dbVolume{}).Where("id = ?", volID).
		Updates(map[string]any{"bytes": int64(u.Bytes), "inodes": int64(u.Inodes)}).Error
	if err != nil {
		t.Fatalf("restore usage: %v", err)
	}
}

// recountUsage returns the usage of a VFS computed from its entries.
func recountUsage(t *testing.T, mod *Module, volID int64) vfsUsage {
	t.Helper()

	bytes, err := mod.db.countContent(volID)
	if err != nil {
		t.Fatalf("count content: %v", err)
	}

	inodes, err := mod.db.countEntries(volID)
	if err != nil {
		t.Fatalf("count entries: %v", err)
	}

	return vfsUsage{Bytes: bytes, Inodes: inodes}
}

// fakeAuth answers Authorize from the rows of the module, then from a set of clauses: the action type, the actor
// and the VFS. It refuses the zero actor, as the auth module does.
type fakeAuth struct {
	authmod.Module
	rows    []authmod.TypedHandler
	clauses map[string]bool

	mu    sync.Mutex
	asked []authapi.Authorizable
}

func newFakeAuth(mod *Module) *fakeAuth {
	a := &fakeAuth{rows: mod.Authorizers(), clauses: map[string]bool{}}
	for _, h := range a.rows {
		if b, ok := h.(interface{ Bind(authmod.Module) }); ok {
			b.Bind(a)
		}
	}
	return a
}

func clauseKey(actionType string, actor, vfs *astral.Identity) string {
	return actionType + "|" + actor.String() + "|" + vfs.String()
}

func (a *fakeAuth) clause(action astral.Object, actor, vfs *astral.Identity) {
	a.clauses[clauseKey(action.ObjectType(), actor, vfs)] = true
}

func (a *fakeAuth) Authorize(ctx *astral.Context, action authapi.Authorizable) bool {
	a.mu.Lock()
	a.asked = append(a.asked, action)
	a.mu.Unlock()

	if action.Actor().IsZero() {
		return false
	}
	for _, h := range a.rows {
		if h.ActionType() == action.ObjectType() && h.Authorize(ctx, action) {
			return true
		}
	}

	var vfs *astral.Identity
	switch v := action.(type) {
	case *vfsapi.ReadAction:
		vfs = v.VFSID
	case *vfsapi.WriteAction:
		vfs = v.VFSID
	}

	return a.clauses[clauseKey(action.ObjectType(), action.Actor(), vfs)]
}

// fakeUser answers the identity of the node's user.
type fakeUser struct {
	user.Module
	id *astral.Identity
}

func (u fakeUser) Identity() *astral.Identity { return u.id }

func testContext() *astral.Context { return astral.NewContext(nil) }

// accessRead and accessWrite ask for the whole VFS.
var (
	accessRead  = readAt("")
	accessWrite = writeAt("")
)

// defaultName is the name of the VFS an op acts on when it names none.
const defaultName = vfsapi.DefaultName
