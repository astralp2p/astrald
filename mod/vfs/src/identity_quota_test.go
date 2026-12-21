package vfs

import (
	"errors"
	"slices"
	"testing"

	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// The tests of the cap of an identity over all its VFSes: criterion 7 of the ticket "VFS: add named VFSes (every
// op takes a name)".

func setCaps(t *testing.T, mod *Module, id *astral.Identity, bytes, inodes uint64) {
	t.Helper()

	if err := mod.db.setIdentityLimits(id, bytes, inodes); err != nil {
		t.Fatalf("setIdentityLimits: %v", err)
	}
}

// TestIdentityCapRefusesBytesThatFitTheVFS: a write that fits the limits of its VFS but not the byte cap of its
// identity is refused with quota exceeded and changes nothing. The cap spans both named VFSes.
func TestIdentityCapRefusesBytesThatFitTheVFS(t *testing.T) {
	f := newNamedFixture(t)
	setCaps(t, f.mod, f.id, 8, 0)
	a, b := f.open("a"), f.open("b")
	ctx := testContext()

	mustWrite(t, a, "/x", "hello")

	// the stream is cut early: b has 3 bytes of room left under the cap
	if left, err := f.mod.computeAllowance(f.b, []string{"y"}); err != nil || left != 3 {
		t.Fatalf("allowance of b = %v, %v; want 3", left, err)
	}
	if err := writeFile(b, "/y", "abcd"); !errors.Is(err, vfsapi.ErrQuotaExceeded) {
		t.Fatalf("a 4-byte write to b: %v, want quota exceeded", err)
	}

	// the transaction checks the cap: a writes 2 bytes while b's write of 3 is open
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
		t.Fatalf("the commit of b past the cap: %v, want quota exceeded", err)
	}

	if got := names(t, b, "/"); len(got) != 0 {
		t.Errorf("a refused write left %v in b", got)
	}
	info := infoOf(t, f.mod, f.b)
	if info.Usage != 0 || info.Inodes != 0 || info.IdentityUsage != 7 || info.IdentityInodes != 2 {
		t.Errorf("after the refusals b = usage %v, inodes %v, identity %v and %v; want 0, 0, 7, 2", info.Usage,
			info.Inodes, info.IdentityUsage, info.IdentityInodes)
	}

	mustWrite(t, b, "/y", "a")
	if err := writeFile(b, "/w", "b"); !errors.Is(err, vfsapi.ErrQuotaExceeded) {
		t.Fatalf("a write past a full cap: %v, want quota exceeded", err)
	}
}

// TestIdentityCapRefusesInodesThatFitTheVFS: a change that fits the limits of its VFS but not the inode cap of its
// identity is refused with no inodes left and changes nothing. A cap below the usage refuses growth only.
func TestIdentityCapRefusesInodesThatFitTheVFS(t *testing.T) {
	f := newNamedFixture(t)
	setCaps(t, f.mod, f.id, 0, 2)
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
	if info := infoOf(t, f.mod, f.a); info.Inodes != 1 || info.Usage != 0 || info.IdentityInodes != 2 {
		t.Errorf("a = %v inodes, %v bytes, identity %v inodes; want 1, 0, 2", info.Inodes, info.Usage,
			info.IdentityInodes)
	}

	setCaps(t, f.mod, f.id, 0, 1)
	if err := b.Remove(ctx, "/e", false); err != nil {
		t.Fatalf("remove under a cap below the usage: %v", err)
	}
	if err := b.Mkdir(ctx, "/f"); !errors.Is(err, vfsapi.ErrNoInodesLeft) {
		t.Fatalf("growth at the cap: %v, want no inodes left", err)
	}
}

// TestIdentityCapDefaultsToTheConfig: an identity without a cap of its own has the caps of the config, and a cap
// set to 0 means no cap.
func TestIdentityCapDefaultsToTheConfig(t *testing.T) {
	f := newNamedFixture(t)
	f.mod.config.IdentityByteLimit, f.mod.config.IdentityInodeLimit = 4, 9

	if err := writeFile(f.open("a"), "/x", "hello"); !errors.Is(err, vfsapi.ErrQuotaExceeded) {
		t.Fatalf("a write past the config cap: %v, want quota exceeded", err)
	}
	if info := infoOf(t, f.mod, f.a); info.IdentityQuota != 4 || info.IdentityInodeLimit != 9 {
		t.Fatalf("info reports the caps %v and %v, want the config's 4 and 9", info.IdentityQuota,
			info.IdentityInodeLimit)
	}

	setCaps(t, f.mod, f.id, 0, 0)
	mustWrite(t, f.open("a"), "/x", "hello")
	if info := infoOf(t, f.mod, f.a); info.IdentityQuota != 0 || info.IdentityInodeLimit != 0 {
		t.Fatalf("info reports the caps %v and %v, want none", info.IdentityQuota, info.IdentityInodeLimit)
	}
}

// TestInfoReportsTheIdentityLevel: mod.vfs.info carries the sums over every VFS of the identity, content held by
// two VFSes counted in each, and the caps of the identity.
func TestInfoReportsTheIdentityLevel(t *testing.T) {
	f := newNamedFixture(t)
	setCaps(t, f.mod, f.id, 100, 50)
	other := createVFS(t, f.mod, astral.GenerateIdentity())

	mustWrite(t, f.open("a"), "/x", "same")
	mustWrite(t, f.open("b"), "/y", "same")
	if err := f.open("b").Mkdir(testContext(), "/d"); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	for _, vol := range []*dbVolume{f.a, f.b} {
		info := infoOf(t, f.mod, vol)
		if info.IdentityUsage != 8 || info.IdentityInodes != 3 || info.IdentityQuota != 100 ||
			info.IdentityInodeLimit != 50 {
			t.Errorf("%v: identity usage %v, inodes %v, quota %v, inode limit %v; want 8, 3, 100, 50", vol.Name,
				info.IdentityUsage, info.IdentityInodes, info.IdentityQuota, info.IdentityInodeLimit)
		}
	}

	if info := infoOf(t, f.mod, other); info.IdentityUsage != 0 || info.IdentityQuota != 0 {
		t.Errorf("another identity: usage %v, quota %v; want 0 and no cap", info.IdentityUsage, info.IdentityQuota)
	}
}

// TestSetIdentityQuota: the op sets both caps of an identity that needs no VFS, asks the manage action with the
// identity and no name, and is refused off a link and to a caller without the manage action.
func TestSetIdentityQuota(t *testing.T) {
	f := newManageFixture(t)
	id := astral.GenerateIdentity()
	qs := func(bytes, inodes string) string {
		return "vfs.set_identity_quota?vfs=" + id.String() + "&bytes=" + bytes + "&inodes=" + inodes
	}
	caps := func() identityLimits {
		got, err := f.mod.db.findIdentityLimits(id, identityLimits{Bytes: 1, Inodes: 1})
		if err != nil {
			t.Fatalf("findIdentityLimits: %v", err)
		}
		return got
	}

	for _, caller := range []*astral.Identity{f.mod.identity, f.user, f.holder} {
		manageExpectError(t, manageOpen(t, f.mod.OpSetIdentityQuota, caller, qs("5", "6"), astral.OriginNetwork),
			vfsapi.ErrNotPermitted)
	}
	manageExpectError(t, manageOpen(t, f.mod.OpSetIdentityQuota, astral.GenerateIdentity(), qs("5", "6"), ""),
		vfsapi.ErrNotPermitted)
	if got := caps(); got != (identityLimits{Bytes: 1, Inodes: 1}) {
		t.Fatalf("a refused call set the caps %+v", got)
	}

	manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpSetIdentityQuota, f.user, qs("10", "20"), ""))
	if got := caps(); got != (identityLimits{Bytes: 10, Inodes: 20}) {
		t.Fatalf("caps %+v, want 10 and 20", got)
	}
	manageExpect[*astral.Ack](t, manageOpen(t, f.mod.OpSetIdentityQuota, f.holder, qs("0", "3"), ""))
	if got := caps(); got != (identityLimits{Bytes: 0, Inodes: 3}) {
		t.Fatalf("caps %+v, want none and 3", got)
	}
	if _, err := f.mod.db.findVolume(id, defaultName); !errors.Is(err, vfsapi.ErrNoSuchVFS) {
		t.Fatalf("setting a cap made a VFS: %v", err)
	}

	mod := testModule(t)
	args := map[string]any{"vfs": id.String(), "bytes": 1, "inodes": 1}
	changeTestAck(t, changeTestRoute(t, mod.OpSetIdentityQuota, mod.identity, args).receive())
	asked := mod.Auth.(*fakeAuth).asked
	if len(asked) == 0 {
		t.Fatal("set_identity_quota asked nothing")
	}
	if a, ok := asked[0].(*vfsapi.ManageAction); !ok || !a.VFSID.IsEqual(id) || a.Name != "" {
		t.Fatalf("set_identity_quota asked %#v, want a manage action on the identity with no name", asked[0])
	}
}
