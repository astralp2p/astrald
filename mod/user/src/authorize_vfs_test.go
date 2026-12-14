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

// readsWalk is connectWalk with the handlers LoadDependencies registers for
// SeeObjects, VFS read and VFS write.
//
// note: the vfs module's handlers are not registered, so the VFS identity and
// the root callers hold nothing here.
func readsWalk(t *testing.T, userID, nodeID *astral.Identity) *authsrc.Module {
	t.Helper()

	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(
		authmod.Func[*auth.SeeObjectsAction](mod.AuthorizeSeeObjects),
		authmod.Func[*vfsapi.ReadAction](mod.AuthorizeVFSRead),
		authmod.Func[*vfsapi.WriteAction](mod.AuthorizeVFSWrite),
	)
	return authority
}

// indexReads indexes an unexpired issuer→subject contract that permits
// SeeObjects, and VFS read and write of vfsID, each delegable delegation hops
// further.
//
// why the VFS in the constraints: a VFS permit covers exactly the VFSes its
// bundle lists, and no VFS without one.
func indexReads(t *testing.T, authority *authsrc.Module, issuer, subject, vfsID *astral.Identity, delegation uint8) {
	t.Helper()

	vfses := astral.NewBundle()
	if err := vfses.Append(vfsID); err != nil {
		t.Fatalf("list the VFS: %v", err)
	}
	c := &auth.Contract{Issuer: issuer, Subject: subject, ExpiresAt: astral.Time(time.Now().Add(time.Hour))}
	for action, constraints := range map[string]*astral.Bundle{
		seeObjectsType:                    nil,
		vfsapi.ReadAction{}.ObjectType():  vfses,
		vfsapi.WriteAction{}.ObjectType(): vfses,
	} {
		c.Permits = append(c.Permits, &auth.Permit{
			Action:      astral.String8(action),
			Constraints: constraints,
			Delegation:  astral.Uint8(delegation),
		})
	}
	indexUnchecked(t, authority, c)
}

// checkReads marks the test failed unless authority answers seeObjects for
// actor's SeeObjects, and vfs for its VFS read and VFS write of vfsID.
func checkReads(t *testing.T, authority *authsrc.Module, who string, actor, vfsID *astral.Identity, seeObjects, vfs bool) {
	t.Helper()

	ctx := astral.NewContext(nil)
	for action, c := range map[string]struct {
		got, want bool
	}{
		"SeeObjects": {authority.Authorize(ctx, seeObjectsAction(actor)), seeObjects},
		"VFS read":   {authority.Authorize(ctx, &vfsapi.ReadAction{Action: auth.NewAction(actor), VFSID: vfsID}), vfs},
		"VFS write":  {authority.Authorize(ctx, &vfsapi.WriteAction{Action: auth.NewAction(actor), VFSID: vfsID}), vfs},
	} {
		if c.got != c.want {
			t.Errorf("%v for %s: authorized %v; want %v", action, who, c.got, c.want)
		}
	}
}

// TestManagementSeeObjectsAndVFSClausesRootChain: a holder of both management
// permits, as a claimed node is, heads a SeeObjects, VFS read and VFS write
// chain on this node. Its permits give their subject the three actions, the
// VFS ones for the VFS they list alone. A holder of ManageSwarmAction alone
// heads the VFS chain and not the SeeObjects one. A host→app link from a
// Member host gives the app none, and a delegable permit from the holder to
// that host carries the three on to the app, so the rights come from the
// holder's link. A holder of another user's swarm holds none.
func TestManagementSeeObjectsAndVFSClausesRootChain(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority := readsWalk(t, userID, nodeID)
	holder, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	swarmManager, managed := astral.GenerateIdentity(), astral.GenerateIdentity()
	host, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	outsider, vfsID := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, holder, time.Hour, user.ManagementActions...)
	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMembership(t, authority, userID, host, time.Hour)
	seedMember(t, authority, astral.GenerateIdentity(), outsider, time.Hour, user.ManagementActions...)
	indexReads(t, authority, holder, subject, vfsID, 0)
	indexReads(t, authority, swarmManager, managed, vfsID, 0)
	indexReads(t, authority, host, app, vfsID, 0)

	checkReads(t, authority, "the holder of both", holder, vfsID, true, true)
	checkReads(t, authority, "the subject of its permits", subject, vfsID, true, true)
	checkReads(t, authority, "the subject, on a VFS its permits do not list", subject, astral.GenerateIdentity(), true, false)
	checkReads(t, authority, "the holder of ManageSwarmAction alone", swarmManager, vfsID, false, true)
	checkReads(t, authority, "the subject of its permits", managed, vfsID, false, true)
	checkReads(t, authority, "a holder of another user's swarm", outsider, vfsID, false, false)
	checkReads(t, authority, "the app of a Member host", app, vfsID, false, false)

	indexReads(t, authority, holder, host, vfsID, 1)

	checkReads(t, authority, "the app through the holder's link", app, vfsID, true, true)
}

// TestManageUserDataReadsObjectsNotVFS: a ManageUserDataAction holder reads
// objects and neither reads nor writes a VFS (c9_userdata); a delegable permit
// for the three actions that it signs gives its subject object reads alone. A
// Member holds none of the three, and its permit gives its subject none.
func TestManageUserDataReadsObjectsNotVFS(t *testing.T) {
	for _, c := range []struct {
		name   string
		powers []string
	}{
		{"ManageUserDataAction holder", []string{manageUserDataAction}},
		{"member", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
			authority := readsWalk(t, userID, nodeID)
			signer, subject, vfsID := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
			seedMember(t, authority, userID, signer, time.Hour, c.powers...)
			indexReads(t, authority, signer, subject, vfsID, 1)

			holds := len(c.powers) > 0
			checkReads(t, authority, "the signer", signer, vfsID, holds, false)
			checkReads(t, authority, "the subject of its permits", subject, vfsID, holds, false)
		})
	}
}

// TestSwarmManagerVFSClausesRefuseAZeroVFS: the VFS read and write clauses
// refuse an action whose VFSID is nil or zero, as the zero identity is never a
// VFS identity (mod/vfs isOwnerOrRoot), and admit the same ManageSwarmAction
// holder for a named VFS.
func TestSwarmManagerVFSClausesRefuseAZeroVFS(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	swarmManager := astral.GenerateIdentity()
	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)

	ctx := astral.NewContext(nil)
	for name, c := range map[string]struct {
		vfsID *astral.Identity
		want  bool
	}{
		"a named VFS":  {astral.GenerateIdentity(), true},
		"a nil VFSID":  {nil, false},
		"a zero VFSID": {&astral.Identity{}, false},
	} {
		read := mod.AuthorizeVFSRead(ctx, &vfsapi.ReadAction{Action: auth.NewAction(swarmManager), VFSID: c.vfsID})
		write := mod.AuthorizeVFSWrite(ctx, &vfsapi.WriteAction{Action: auth.NewAction(swarmManager), VFSID: c.vfsID})
		if read != c.want || write != c.want {
			t.Errorf("VFS read and write of %s by a ManageSwarmAction holder: %v and %v; want %v", name, read, write, c.want)
		}
	}
}
