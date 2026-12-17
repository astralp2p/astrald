package user

import (
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

// readsWalk is connectWalk with the SeeObjects handlers LoadDependencies
// registers.
//
// note: the vfs module's handlers are not registered, so the VFS identity and
// this node hold no VFS action here.
func readsWalk(t *testing.T, userID, nodeID *astral.Identity) *authsrc.Module {
	t.Helper()

	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(authmod.Func[*authapi.SeeObjectsAction](mod.AuthorizeSeeObjects), mod.trustedSeeObjectsAuthorizer())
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
	c := &authapi.Contract{Issuer: issuer, Subject: subject, ExpiresAt: astral.Time(time.Now().Add(time.Hour))}
	for action, constraints := range map[string]*astral.Bundle{
		seeObjectsType:                    nil,
		vfsapi.ReadAction{}.ObjectType():  vfses,
		vfsapi.WriteAction{}.ObjectType(): vfses,
	} {
		c.Clauses = append(c.Clauses, &authapi.Clause{
			Type:        astral.String8(action),
			Constraints: constraints,
			Delegation:  astral.Uint8(delegation),
		})
	}
	indexUnchecked(t, authority, c)
}

// checkReads marks the test failed unless authority answers seeObjects for
// actor's SeeObjects, read for its VFS read and write for its VFS write of
// vfsID.
func checkReads(t *testing.T, authority *authsrc.Module, who string, actor, vfsID *astral.Identity, seeObjects, read, write bool) {
	t.Helper()

	ctx := astral.NewContext(nil)
	for action, c := range map[string]struct {
		got, want bool
	}{
		"SeeObjects": {authority.Authorize(ctx, seeObjectsAction(actor)), seeObjects},
		"VFS read":   {authority.Authorize(ctx, &vfsapi.ReadAction{Action: authapi.NewAction(actor), VFSID: vfsID}), read},
		"VFS write":  {authority.Authorize(ctx, &vfsapi.WriteAction{Action: authapi.NewAction(actor), VFSID: vfsID}), write},
	} {
		if c.got != c.want {
			t.Errorf("%v for %s: authorized %v; want %v", action, who, c.got, c.want)
		}
	}
}

// TestReadsByRole: the user reads and writes every VFS. A manager and a
// trusted member read objects and every VFS, and write none. A contract
// either signs passes the reads it carries on to its subject, the VFS read for
// the VFS it lists alone; SeeObjects passes on from a manager alone. A member
// and an outsider read nothing, and a member's contract carries nothing.
func TestReadsByRole(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority := readsWalk(t, userID, nodeID)
	privileged, trusted, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	outsider, vfsID := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, privileged, time.Hour, managerRole)
	seedMember(t, authority, userID, trusted, time.Hour, trustedRole)
	seedMember(t, authority, userID, member, time.Hour)
	seedMember(t, authority, astral.GenerateIdentity(), outsider, time.Hour, managerRole)
	ofManager, ofTrusted, ofMember := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	indexReads(t, authority, privileged, ofManager, vfsID, 0)
	indexReads(t, authority, trusted, ofTrusted, vfsID, 0)
	indexReads(t, authority, member, ofMember, vfsID, 0)

	checkReads(t, authority, "the user", userID, vfsID, true, true, true)
	checkReads(t, authority, "a manager", privileged, vfsID, true, true, false)
	checkReads(t, authority, "a trusted member", trusted, vfsID, true, true, false)
	checkReads(t, authority, "a member", member, vfsID, false, false, false)
	checkReads(t, authority, "a manager of another user's swarm", outsider, vfsID, false, false, false)
	checkReads(t, authority, "the subject of a manager's permits", ofManager, vfsID, true, true, false)
	checkReads(t, authority, "the subject, on a VFS its permits do not list", ofManager, astral.GenerateIdentity(), true, false, false)
	checkReads(t, authority, "the subject of a trusted member's permits", ofTrusted, vfsID, false, true, false)
	checkReads(t, authority, "the subject of a member's permits", ofMember, vfsID, false, false, false)
}

// TestTrustedMemberReadsRepositoryObjects: the user, a trusted member and a
// manager read and search repository objects; a member, an expelled trusted
// member and an outsider do not.
func TestTrustedMemberReadsRepositoryObjects(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	privileged, trusted, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	expelled, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, privileged, time.Hour, managerRole)
	seedMember(t, authority, userID, trusted, time.Hour, trustedRole)
	seedMember(t, authority, userID, member, time.Hour)
	seedMember(t, authority, userID, expelled, time.Hour, trustedRole)
	seedMember(t, authority, astral.GenerateIdentity(), outsider, time.Hour, trustedRole)
	seedBans(t, mod, sampleSigned(userID, expelled))

	ctx := astral.NewContext(nil)
	object := &astral.ObjectID{}
	for _, c := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"the user", userID, true},
		{"a manager", privileged, true},
		{"a trusted member", trusted, true},
		{"a member", member, false},
		{"an expelled trusted member", expelled, false},
		{"an outsider", outsider, false},
	} {
		read := authority.Authorize(ctx, &objectsapi.ReadObjectAction{Check: authapi.NewCheck(c.id), ObjectID: object})
		search := authority.Authorize(ctx, &objectsapi.SearchObjectAction{Check: authapi.NewCheck(c.id), ObjectID: object})
		if read != c.want || search != c.want {
			t.Errorf("%s: read %v, search %v; want %v", c.name, read, search, c.want)
		}
	}
}
