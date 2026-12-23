package vfs

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	"gorm.io/gorm"
)

// The tests of the limits of an identity, which cover all its VFSes together: criterion 7 of the ticket "VFS: add
// named VFSes (every op takes a name)", as the operator reworded it on 2026-12-23, and criterion 2 of the ticket
// "Named VFS rework: per-identity limits in astral-go and astrald".

// setLimits sets the byte and the inode limit of an identity, as vfs.set_quota does, and leaves its VFS limit as
// it is.
func setLimits(t *testing.T, mod *Module, id *astral.Identity, bytes, inodes uint64) {
	t.Helper()

	if err := mod.db.setIdentityLimits(id, limitUpdate{Bytes: &bytes, Inodes: &inodes}); err != nil {
		t.Fatalf("setIdentityLimits: %v", err)
	}
}

// setVFSLimit sets the VFS limit of an identity, as vfs.set_quota does, and leaves its other limits as they are.
func setVFSLimit(t *testing.T, mod *Module, id *astral.Identity, vfses uint64) {
	t.Helper()

	if err := mod.db.setIdentityLimits(id, limitUpdate{VFSes: &vfses}); err != nil {
		t.Fatalf("setIdentityLimits: %v", err)
	}
}

// limitsOf returns the limits of an identity in effect, the config's for each limit never set.
func limitsOf(t *testing.T, mod *Module, id *astral.Identity) identityLimits {
	t.Helper()

	limits, err := mod.db.findIdentityLimits(id, mod.config.identityLimits())
	if err != nil {
		t.Fatalf("findIdentityLimits: %v", err)
	}

	return limits
}

// countVolumesOf returns the number of VFSes of an identity.
func countVolumesOf(t *testing.T, mod *Module, id *astral.Identity) uint64 {
	t.Helper()

	n, err := mod.db.countVolumes(id)
	if err != nil {
		t.Fatalf("countVolumes: %v", err)
	}

	return n
}

// TestIdentityLimitRefusesBytesAcrossVFSes: a write to one VFS that takes the identity's total over its byte limit
// is refused with quota exceeded and changes nothing. The stream is cut off at the identity's byte room, and the
// transaction checks the limit again.
func TestIdentityLimitRefusesBytesAcrossVFSes(t *testing.T) {
	f := newNamedFixture(t)
	setLimits(t, f.mod, f.id, 8, 0)
	a, b := f.open("a"), f.open("b")
	ctx := testContext()

	mustWrite(t, a, "/x", "hello")

	// the stream is cut early: b has 3 bytes of room left under the identity's limit
	if left, err := f.mod.computeAllowance(f.b, []string{"y"}); err != nil || left != 3 {
		t.Fatalf("allowance of b = %v, %v; want 3", left, err)
	}
	if err := writeFile(b, "/y", "abcd"); !errors.Is(err, vfsapi.ErrQuotaExceeded) {
		t.Fatalf("a 4-byte write to b: %v, want quota exceeded", err)
	}

	// the transaction checks the limit: a writes 2 bytes while b's write of 3 is open
	w, err := b.Write(ctx, "/y")
	if err != nil {
		t.Fatalf("open the writer of b: %v", err)
	}
	defer w.Discard()
	if _, err = w.Write([]byte("abc")); err != nil {
		t.Fatalf("write to b: %v", err)
	}
	mustWrite(t, a, "/z", "12")
	if _, err = w.Commit(); !errors.Is(err, vfsapi.ErrQuotaExceeded) {
		t.Fatalf("the commit of b past the limit: %v, want quota exceeded", err)
	}

	if got := names(t, b, "/"); len(got) != 0 {
		t.Errorf("a refused write left %v in b", got)
	}
	info := infoOf(t, f.mod, f.b)
	if info.VFSUsage != 0 || info.VFSInodes != 0 || info.Usage != 7 || info.Inodes != 2 {
		t.Errorf("after the refusals b = own usage %v, own inodes %v, identity %v and %v; want 0, 0, 7, 2",
			info.VFSUsage, info.VFSInodes, info.Usage, info.Inodes)
	}

	mustWrite(t, b, "/y", "a")
	if err := writeFile(b, "/w", "b"); !errors.Is(err, vfsapi.ErrQuotaExceeded) {
		t.Fatalf("a write past a full limit: %v, want quota exceeded", err)
	}
}

// TestIdentityLimitRefusesInodesAcrossVFSes: a change to one VFS that takes the identity's total over its inode
// limit is refused with no inodes left and changes nothing. A limit below the usage refuses growth only.
func TestIdentityLimitRefusesInodesAcrossVFSes(t *testing.T) {
	f := newNamedFixture(t)
	setLimits(t, f.mod, f.id, 0, 2)
	a, b := f.open("a"), f.open("b")
	ctx := testContext()

	if err := a.Mkdir(ctx, "/d"); err != nil {
		t.Fatalf("mkdir in a: %v", err)
	}
	if err := b.Mkdir(ctx, "/e"); err != nil {
		t.Fatalf("mkdir in b: %v", err)
	}
	if err := b.Mkdir(ctx, "/f"); !errors.Is(err, vfsapi.ErrNoInodesLeft) {
		t.Fatalf("a third folder: %v, want no inodes left", err)
	}
	if err := writeFile(a, "/g", "x"); !errors.Is(err, vfsapi.ErrNoInodesLeft) {
		t.Fatalf("a third entry, a file: %v, want no inodes left", err)
	}

	if got := names(t, b, "/"); !slices.Equal(got, []string{"e"}) {
		t.Errorf("entries of b = %v, want e", got)
	}
	if info := infoOf(t, f.mod, f.a); info.VFSInodes != 1 || info.VFSUsage != 0 || info.Inodes != 2 {
		t.Errorf("a = %v own inodes, %v own bytes, identity %v inodes; want 1, 0, 2", info.VFSInodes, info.VFSUsage,
			info.Inodes)
	}

	setLimits(t, f.mod, f.id, 0, 1)
	if err := b.Remove(ctx, "/e", false); err != nil {
		t.Fatalf("remove under a limit below the usage: %v", err)
	}
	if err := b.Mkdir(ctx, "/f"); !errors.Is(err, vfsapi.ErrNoInodesLeft) {
		t.Fatalf("growth at the limit: %v, want no inodes left", err)
	}
}

// TestChangeThatDoesNotGrowPassesAboveALimit: with the identity above both limits, a change that grows neither its
// bytes nor its inodes passes, and growth in one is refused by that limit alone.
func TestChangeThatDoesNotGrowPassesAboveALimit(t *testing.T) {
	f := newNamedFixture(t)
	a, b := f.open("a"), f.open("b")
	ctx := testContext()

	mustWrite(t, a, "/x", "hello")
	mustWrite(t, b, "/y", "abc")
	if err := b.Mkdir(ctx, "/d"); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	setLimits(t, f.mod, f.id, 1, 1) // the identity holds 8 bytes and 3 inodes

	mustWrite(t, a, "/x", "hi") // smaller content
	if _, err := b.Move(ctx, "/y", "/d/y"); err != nil {
		t.Fatalf("move above the limits: %v", err)
	}
	if _, err := a.Chtimes(ctx, "/x", time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)); err != nil {
		t.Fatalf("chtimes above the limits: %v", err)
	}
	if err := b.Remove(ctx, "/d/y", false); err != nil {
		t.Fatalf("remove above the limits: %v", err)
	}
	if info := infoOf(t, f.mod, f.a); info.Usage != 2 || info.Inodes != 2 {
		t.Fatalf("identity usage %v bytes, %v inodes; want 2 and 2", info.Usage, info.Inodes)
	}

	// growth is still refused: in bytes, and in inodes alone (a folder, or an empty file, adds no bytes)
	if err := writeFile(a, "/z", "new"); !errors.Is(err, vfsapi.ErrQuotaExceeded) {
		t.Fatalf("growth in bytes: %v, want quota exceeded", err)
	}
	if err := a.Mkdir(ctx, "/e"); !errors.Is(err, vfsapi.ErrNoInodesLeft) {
		t.Fatalf("growth in inodes alone, a folder: %v, want no inodes left", err)
	}
	if err := writeFile(a, "/w", ""); !errors.Is(err, vfsapi.ErrNoInodesLeft) {
		t.Fatalf("growth in inodes alone, an empty file: %v, want no inodes left", err)
	}

	// with no inode limit, growth in inodes alone passes the byte limit the identity is above
	setLimits(t, f.mod, f.id, 1, 0)
	if err := a.Mkdir(ctx, "/e"); err != nil {
		t.Fatalf("mkdir above the byte limit: %v", err)
	}
	mustWrite(t, a, "/w", "")
}

// TestWriteCutsOffAStreamAtTheIdentitysByteRoom: vfs.write to one VFS cuts its stream off at the bytes the
// identity has left over all its VFSes, and nothing is committed.
func TestWriteCutsOffAStreamAtTheIdentitysByteRoom(t *testing.T) {
	mod, _, repo := changeTestModule(t)
	id := astral.GenerateIdentity()
	a, b := createNamedVFS(t, mod, id, "a"), createNamedVFS(t, mod, id, "b")
	setLimits(t, mod, id, 10, 0)

	changeTestEntry(t, changeTestWrite(t, mod, a, "/f", "1234567"))
	if _, committed, _ := repo.counts(); committed != 1 {
		t.Fatalf("%d objects committed, want 1", committed)
	}

	changeTestErr(t, changeTestWrite(t, mod, b, "/g", "abcd"), vfsapi.ErrQuotaExceeded)
	if _, committed, discarded := repo.counts(); committed != 1 || discarded != 1 {
		t.Errorf("committed %d, discarded %d; want 1 and 1: the stream to b is cut off, not committed",
			committed, discarded)
	}
	if changeTestFind(t, mod, b, "/g") != nil {
		t.Error("a cut-off write left an entry")
	}

	changeTestEntry(t, changeTestWrite(t, mod, b, "/g", "abc"))

	// no byte limit leaves no cut-off
	setLimits(t, mod, id, 0, 0)
	if left, err := mod.computeAllowance(b, []string{"h"}); err != nil || left != 1<<64-1 {
		t.Fatalf("allowance without a byte limit = %v, %v; want no limit", left, err)
	}
}

// TestVFSLimitRefusesTheSeventeenthVFS: under the default VFS limit of 16, the default VFS included, the 17th VFS
// of an identity is refused with no vfses left and nothing is created. Creating a VFS that exists still succeeds
// and counts nothing, through the Go API and through vfs.create.
func TestVFSLimitRefusesTheSeventeenthVFS(t *testing.T) {
	mod := testModule(t)
	id := astral.GenerateIdentity()
	if mod.config.VFSLimit != 16 || defaultConfig.VFSLimit != 16 {
		t.Fatalf("the default VFS limit is %v, want 16", defaultConfig.VFSLimit)
	}

	createVFS(t, mod, id)
	for i := 1; i < 16; i++ {
		createNamedVFS(t, mod, id, fmt.Sprintf("v%02d", i))
	}
	if n := countVolumesOf(t, mod, id); n != 16 {
		t.Fatalf("%d VFSes, want 16", n)
	}

	if err := mod.CreateVFS(id, "v16"); !errors.Is(err, vfsapi.ErrNoVFSesLeft) {
		t.Fatalf("the 17th VFS: %v, want no vfses left", err)
	}
	if _, err := mod.db.findVolume(id, "v16"); !errors.Is(err, vfsapi.ErrNoSuchVFS) {
		t.Fatalf("a refused create made the VFS: %v", err)
	}

	// a VFS that exists answers as before and counts nothing
	for _, name := range []string{defaultName, "", "v15"} {
		if err := mod.CreateVFS(id, name); err != nil {
			t.Fatalf("CreateVFS of the existing %q: %v", name, err)
		}
	}
	node := mod.identity
	changeTestAck(t, changeTestRoute(t, mod.OpCreate, node, map[string]any{"vfs": id.String(), "name": "v01"}).receive())
	changeTestAck(t, changeTestRoute(t, mod.OpCreate, node, map[string]any{"vfs": id.String()}).receive())
	changeTestErr(t, changeTestRoute(t, mod.OpCreate, node, map[string]any{"vfs": id.String(), "name": "v16"}).receive(),
		vfsapi.ErrNoVFSesLeft)
	if n := countVolumesOf(t, mod, id); n != 16 {
		t.Fatalf("%d VFSes after the refusals, want 16", n)
	}

	// another identity counts its own VFSes
	createVFS(t, mod, astral.GenerateIdentity())

	// a VFS limit of 0 means no limit
	setVFSLimit(t, mod, id, 0)
	createNamedVFS(t, mod, id, "v16")
	createNamedVFS(t, mod, id, "v17")

	// a VFS limit below the count is accepted: it removes nothing and refuses new VFSes
	setVFSLimit(t, mod, id, 2)
	if err := mod.CreateVFS(id, "v18"); !errors.Is(err, vfsapi.ErrNoVFSesLeft) {
		t.Fatalf("a VFS past a limit below the count: %v, want no vfses left", err)
	}
	if n := countVolumesOf(t, mod, id); n != 18 {
		t.Fatalf("%d VFSes, want 18", n)
	}

	// the config's limit holds for an identity whose VFS limit was never set, read when it is checked
	other := astral.GenerateIdentity()
	mod.config.VFSLimit = 1
	createVFS(t, mod, other)
	if err := mod.CreateVFS(other, "second"); !errors.Is(err, vfsapi.ErrNoVFSesLeft) {
		t.Fatalf("a second VFS under a config limit of 1: %v, want no vfses left", err)
	}
}

// TestLoadChecksTheVFSLimitOfTheNode: Load creates the node's default VFS through the same check, so a node whose
// VFS limit is reached fails to load, and a node whose default VFS exists loads whatever its count.
func TestLoadChecksTheVFSLimitOfTheNode(t *testing.T) {
	for _, tc := range []struct {
		name     string
		existing string
		want     error
	}{
		{"default missing", "other", vfsapi.ErrNoVFSesLeft},
		{"default exists", defaultName, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			db := &DB{gdb}
			if err := db.migrate(); err != nil {
				t.Fatalf("migrate: %v", err)
			}
			if err := db.inTx(func(tx *DB) error {
				_, err := tx.createVolume(node, tc.existing)
				return err
			}); err != nil {
				t.Fatalf("createVolume: %v", err)
			}
			one := uint64(1)
			if err := db.setIdentityLimits(node, limitUpdate{VFSes: &one}); err != nil {
				t.Fatalf("setIdentityLimits: %v", err)
			}

			l := log.New(node)
			l.SetFilter(func(*log.Entry) bool { return false })

			_, err = Loader{}.Load(authzNode{id: node}, authzAssets{db: gdb}, l)
			switch {
			case tc.want == nil && err != nil:
				t.Fatalf("Load = %v, want nil", err)
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Fatalf("Load = %v, want %v", err, tc.want)
			}

			if n, err := db.countVolumes(node); err != nil || n != 1 {
				t.Fatalf("the node holds %d VFSes, %v; want 1", n, err)
			}
		})
	}
}

// TestSetQuotaLeavesAnOmittedLimit: vfs.set_quota sets the limits it is given and leaves the others as they were.
// A limit never set follows the config, read when it is checked; a limit set, 0 included, no longer does. The
// identity needs no VFS, and none is made.
func TestSetQuotaLeavesAnOmittedLimit(t *testing.T) {
	f := newManageFixture(t)
	id := astral.GenerateIdentity()
	def := f.mod.config.identityLimits()
	set := func(args string) {
		t.Helper()
		manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpSetQuota, f.user, "vfs.set_quota?vfs="+id.String()+args, ""))
	}
	expect := func(want identityLimits) {
		t.Helper()
		if got := limitsOf(t, f.mod, id); got != want {
			t.Fatalf("limits %+v, want %+v", got, want)
		}
	}

	set("&bytes=10")
	expect(identityLimits{Bytes: 10, Inodes: def.Inodes, VFSes: def.VFSes})

	f.mod.config.InodeLimit, f.mod.config.VFSLimit = 5, 2
	expect(identityLimits{Bytes: 10, Inodes: 5, VFSes: 2})

	set("&inodes=3&vfses=0")
	expect(identityLimits{Bytes: 10, Inodes: 3, VFSes: 0})

	f.mod.config.ByteLimit, f.mod.config.InodeLimit, f.mod.config.VFSLimit = 1, 1, 1
	expect(identityLimits{Bytes: 10, Inodes: 3, VFSes: 0})

	set("")
	expect(identityLimits{Bytes: 10, Inodes: 3, VFSes: 0})

	set("&bytes=0&vfses=4")
	expect(identityLimits{Bytes: 0, Inodes: 3, VFSes: 4})

	if n := countVolumesOf(t, f.mod, id); n != 0 {
		t.Fatalf("setting the limits made %d VFSes", n)
	}

	// another identity keeps following the config
	if got := limitsOf(t, f.mod, astral.GenerateIdentity()); got != f.mod.config.identityLimits() {
		t.Fatalf("another identity has the limits %+v, want the config's", got)
	}
}

// TestSetQuotaIsAdministrationOfTheIdentity: vfs.set_quota asks the manage action with the identity and no name. It
// is refused off a link, to a caller without the manage action and for the zero identity, and a refused call sets
// nothing.
func TestSetQuotaIsAdministrationOfTheIdentity(t *testing.T) {
	f := newManageFixture(t)
	id := astral.GenerateIdentity()
	qs := func(target string) string { return "vfs.set_quota?vfs=" + target + "&bytes=5&inodes=6&vfses=7" }
	rows := func() int64 {
		var n int64
		if err := f.mod.db.Model(&dbIdentityLimit{}).Count(&n).Error; err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}

	for _, caller := range []*astral.Identity{f.mod.identity, f.user, f.holder} {
		manageExpectError(t, manageOpen(t, f.mod.OpSetQuota, caller, qs(id.String()), astral.OriginNetwork),
			vfsapi.ErrNotPermitted)
	}
	manageExpectError(t, manageOpen(t, f.mod.OpSetQuota, astral.GenerateIdentity(), qs(id.String()), ""),
		vfsapi.ErrNotPermitted)
	zero := (&astral.Identity{}).String()
	for _, caller := range []*astral.Identity{f.mod.identity, f.user, f.holder} {
		manageExpectError(t, manageOpen(t, f.mod.OpSetQuota, caller, qs(zero), ""), vfsapi.ErrNotPermitted)
	}
	if n := rows(); n != 0 {
		t.Fatalf("refused calls stored %d rows of limits", n)
	}
	if got := limitsOf(t, f.mod, id); got != f.mod.config.identityLimits() {
		t.Fatalf("a refused call set the limits %+v", got)
	}

	manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpSetQuota, f.user, qs(id.String()), ""))
	if got := limitsOf(t, f.mod, id); got != (identityLimits{Bytes: 5, Inodes: 6, VFSes: 7}) {
		t.Fatalf("limits %+v, want 5, 6 and 7", got)
	}
	manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpSetQuota, f.holder, "vfs.set_quota?vfs="+id.String()+"&vfses=8", ""))
	if got := limitsOf(t, f.mod, id); got != (identityLimits{Bytes: 5, Inodes: 6, VFSes: 8}) {
		t.Fatalf("limits %+v, want 5, 6 and 8", got)
	}

	mod := testModule(t)
	args := map[string]any{"vfs": id.String(), "name": "docs", "bytes": 1}
	changeTestAck(t, changeTestRoute(t, mod.OpSetQuota, mod.identity, args).receive())
	asked := mod.Auth.(*fakeAuth).asked
	if len(asked) == 0 {
		t.Fatal("set_quota asked nothing")
	}
	if a, ok := asked[0].(*vfsapi.ManageAction); !ok || !a.VFSID.IsEqual(id) || a.Name != "" {
		t.Fatalf("set_quota asked %#v, want a manage action on the identity with no name", asked[0])
	}
}

// TestInfoReportsTheIdentityAndTheVFS: mod.vfs.info carries the identity's totals over all its VFSes, content held
// by two VFSes counted in each, and its limits in effect, the config's for a limit never set; the usage of the VFS
// alone; and the identity's count of VFSes and VFS limit.
func TestInfoReportsTheIdentityAndTheVFS(t *testing.T) {
	f := newNamedFixture(t)
	setLimits(t, f.mod, f.id, 100, 50)
	other := createVFS(t, f.mod, astral.GenerateIdentity())

	mustWrite(t, f.open("a"), "/x", "same")
	mustWrite(t, f.open("b"), "/y", "same")
	if err := f.open("b").Mkdir(testContext(), "/d"); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	for _, tc := range []struct {
		vol                 *dbVolume
		vfsUsage, vfsInodes astral.Uint64
	}{
		{f.a, 4, 1},
		{f.b, 4, 2},
	} {
		info := infoOf(t, f.mod, tc.vol)
		if string(info.Name) != tc.vol.Name || info.Usage != 8 || info.Inodes != 3 || info.Quota != 100 ||
			info.InodeLimit != 50 || info.VFSUsage != tc.vfsUsage || info.VFSInodes != tc.vfsInodes ||
			info.VFSCount != 2 || info.VFSLimit != astral.Uint64(defaultVFSLimit) {
			t.Errorf("%v: %+v; want usage 8, inodes 3, quota 100, inode limit 50, own usage %v, own inodes %v, "+
				"count 2, VFS limit %v", tc.vol.Name, *info, tc.vfsUsage, tc.vfsInodes, defaultVFSLimit)
		}
	}

	info := infoOf(t, f.mod, other)
	if info.Usage != 0 || info.Inodes != 0 || info.Quota != astral.Uint64(defaultByteLimit) ||
		info.InodeLimit != astral.Uint64(defaultInodeLimit) || info.VFSUsage != 0 || info.VFSInodes != 0 ||
		info.VFSCount != 1 || info.VFSLimit != astral.Uint64(defaultVFSLimit) {
		t.Errorf("another identity: %+v; want no usage, the config's limits and a count of 1", *info)
	}

	// a limit never set is reported with the config's value when info is read
	f.mod.config.ByteLimit, f.mod.config.VFSLimit = 0, 3
	if info := infoOf(t, f.mod, f.a); info.Quota != 100 || info.VFSLimit != 3 {
		t.Errorf("after a config change a reports quota %v, VFS limit %v; want 100 and 3", info.Quota, info.VFSLimit)
	}
	if info := infoOf(t, f.mod, other); info.Quota != 0 || info.VFSLimit != 3 {
		t.Errorf("after a config change the other reports quota %v, VFS limit %v; want 0 and 3", info.Quota,
			info.VFSLimit)
	}
}
