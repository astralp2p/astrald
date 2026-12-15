package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

// swarmStateReadWalk is connectWalk with the VFS handlers LoadDependencies
// registers: the member's read of /swarmstate (NodeLocal), and the
// ManageSwarmAction holder's read and write.
//
// note: the vfs module's handlers are not registered, so the VFS identity and
// the root callers hold nothing here.
func swarmStateReadWalk(t *testing.T, userID, nodeID *astral.Identity) (*authsrc.Module, *Module) {
	t.Helper()

	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(
		authmod.Func[*vfsapi.ReadAction](mod.AuthorizeVFSRead),
		authmod.NodeLocal(authmod.Func[*vfsapi.ReadAction](mod.AuthorizeMemberSwarmStateRead)),
		authmod.Func[*vfsapi.WriteAction](mod.AuthorizeVFSWrite),
	)
	return authority, mod
}

func vfsRead(actor, vfsID *astral.Identity, path string) *vfsapi.ReadAction {
	return &vfsapi.ReadAction{Action: auth.NewAction(actor), VFSID: vfsID, Path: astral.String16(path)}
}

// entryPath is the path of a file of SwarmState: the kind folder of signed
// contracts, and an entry ID.
func entryPath(t *testing.T) string {
	t.Helper()

	id, err := astral.ResolveObjectID(astral.NewString8("an entry"))
	if err != nil {
		t.Fatal(err)
	}
	return user.SwarmStateDir + "/" + auth.SignedContract{}.ObjectType() + "/" + id.String()
}

// TestMemberSwarmStateReadAllowsTheFolderAndBelow: a member holding a
// Membership alone reads the folder, a kind folder and a file under it on
// this node's own VFS.
func TestMemberSwarmStateReadAllowsTheFolderAndBelow(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := swarmStateReadWalk(t, userID, nodeID)
	member := astral.GenerateIdentity()
	seedMembership(t, authority, userID, member, time.Hour)

	ctx := astral.NewContext(nil)
	for _, path := range []string{
		user.SwarmStateDir,
		user.SwarmStateDir + "/" + auth.SignedContract{}.ObjectType(),
		entryPath(t),
	} {
		if !authority.Authorize(ctx, vfsRead(member, nodeID, path)) {
			t.Errorf("a member reading %q: refused; want allowed", path)
		}
	}
}

// TestMemberSwarmStateReadRefusesOtherPaths: the member is refused every path
// outside the folder, every path the vfs would not parse, and every other VFS.
func TestMemberSwarmStateReadRefusesOtherPaths(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := swarmStateReadWalk(t, userID, nodeID)
	member := astral.GenerateIdentity()
	seedMembership(t, authority, userID, member, time.Hour)
	entry := entryPath(t)

	ctx := astral.NewContext(nil)
	for name, c := range map[string]struct {
		vfsID *astral.Identity
		path  string
	}{
		"the root":             {nodeID, "/"},
		"an empty path":        {nodeID, ""},
		"another folder":       {nodeID, "/x"},
		"a longer name":        {nodeID, "/swarmstatex"},
		"a longer name below":  {nodeID, "/swarmstatex/y"},
		"a dot-dot name":       {nodeID, "/swarmstate/../x"},
		"a dot name":           {nodeID, "/swarmstate/./x"},
		"an empty name":        {nodeID, "/swarmstate//x"},
		"a trailing slash":     {nodeID, "/swarmstate/"},
		"no leading slash":     {nodeID, "swarmstate/x"},
		"another VFS":          {astral.GenerateIdentity(), entry},
		"the user's VFS":       {userID, entry},
		"the member's own VFS": {member, entry},
		"a nil VFS":            {nil, entry},
		"a zero VFS":           {&astral.Identity{}, entry},
	} {
		if authority.Authorize(ctx, vfsRead(member, c.vfsID, c.path)) {
			t.Errorf("a member reading %s (%q): allowed; want refused", name, c.path)
		}
	}
}

// TestMemberIsRefusedSwarmStateWrites: the member writes nothing under the
// folder, the folder itself included.
func TestMemberIsRefusedSwarmStateWrites(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := swarmStateReadWalk(t, userID, nodeID)
	member := astral.GenerateIdentity()
	seedMembership(t, authority, userID, member, time.Hour)

	ctx := astral.NewContext(nil)
	for _, path := range []string{user.SwarmStateDir, entryPath(t)} {
		write := &vfsapi.WriteAction{Action: auth.NewAction(member), VFSID: nodeID, Path: astral.String16(path)}
		if authority.Authorize(ctx, write) {
			t.Errorf("a member writing %q: allowed; want refused", path)
		}
	}
}

// TestSwarmStateReadRefusesNonMemberExpelledAndUnknownBans: a node without a
// Membership, a member of another user's swarm, a member the user expelled,
// and any member while the bans are unknown are refused the folder.
func TestSwarmStateReadRefusesNonMemberExpelledAndUnknownBans(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := swarmStateReadWalk(t, userID, nodeID)
	member, expelled := astral.GenerateIdentity(), astral.GenerateIdentity()
	stranger, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMembership(t, authority, userID, member, time.Hour)
	seedMembership(t, authority, userID, expelled, time.Hour)
	seedMembership(t, authority, astral.GenerateIdentity(), outsider, time.Hour)
	entry := entryPath(t)
	ctx := astral.NewContext(nil)

	if !authority.Authorize(ctx, vfsRead(expelled, nodeID, entry)) {
		t.Fatal("a member before its expulsion: refused; want allowed")
	}
	seedBans(t, mod, sampleSigned(userID, expelled))

	for name, id := range map[string]*astral.Identity{
		"a node without a Membership":      stranger,
		"a member of another user's swarm": outsider,
		"a member the user expelled":       expelled,
		"the zero identity":                {},
	} {
		if authority.Authorize(ctx, vfsRead(id, nodeID, entry)) {
			t.Errorf("%s: allowed; want refused", name)
		}
	}
	if !authority.Authorize(ctx, vfsRead(member, nodeID, entry)) {
		t.Fatal("a member after another's expulsion: refused; want allowed")
	}

	mod.bans.Store(nil)
	if authority.Authorize(ctx, vfsRead(member, nodeID, entry)) {
		t.Error("a member while the bans are unknown: allowed; want refused")
	}
	if mod.AuthorizeMemberSwarmStateRead(ctx, vfsRead(member, nodeID, entry)) {
		t.Error("the handler alone, while the bans are unknown: allowed; want refused")
	}
}

// TestSwarmStateReadIsNodeLocal: a member's read permit to its app, delegable
// and listing this node's VFS, gives the app no read of the folder here, while
// the member reads it as itself.
func TestSwarmStateReadIsNodeLocal(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := swarmStateReadWalk(t, userID, nodeID)
	member, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMembership(t, authority, userID, member, time.Hour)
	vfses := astral.NewBundle()
	if err := vfses.Append(nodeID); err != nil {
		t.Fatalf("list the VFS: %v", err)
	}
	indexPermitObject(t, authority, member, app, &auth.Permit{
		Action:      astral.String8(vfsapi.ReadAction{}.ObjectType()),
		Constraints: vfses,
		Delegation:  1,
	})
	entry := entryPath(t)
	ctx := astral.NewContext(nil)

	if !authority.Authorize(ctx, vfsRead(member, nodeID, entry)) {
		t.Fatal("the member as itself: refused; want allowed")
	}
	if authority.Authorize(ctx, vfsRead(app, nodeID, entry)) {
		t.Fatal("the app through the member's permit: allowed; want refused")
	}
}
