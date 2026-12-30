package user

import (
	"maps"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

// indexReads indexes an unexpired issuer→subject contract that permits
// object reads, and VFS read and write of vfsID, each delegable delegation
// hops further.
//
// why the VFS in the constraints: a VFS clause covers exactly the VFSes its
// bundle lists, and no VFS without one.
func indexReads(t *testing.T, authority *authsrc.Module, issuer, subject, vfsID *astral.Identity, delegation uint8) {
	t.Helper()

	vfses := astral.NewBundle()
	if err := vfses.Append(vfsID); err != nil {
		t.Fatalf("list the VFS: %v", err)
	}
	c := &authapi.Contract{Issuer: issuer, Subject: subject, ExpiresAt: astral.Time(time.Now().Add(time.Hour))}
	for action, constraints := range map[string]*astral.Bundle{
		readObjectType:                    nil,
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

// checkReads marks the test failed unless authority answers objects for
// actor's object read, read for its VFS read and write for its VFS write of
// vfsID.
func checkReads(t *testing.T, authority *authsrc.Module, who string, actor, vfsID *astral.Identity, objects, read, write bool) {
	t.Helper()

	ctx := astral.NewContext(nil)
	for action, c := range map[string]struct {
		got, want bool
	}{
		"object read": {authority.Authorize(ctx, &objectsapi.ReadObjectAction{Check: authapi.NewCheck(actor)}), objects},
		"VFS read":    {authority.Authorize(ctx, &vfsapi.ReadAction{Check: authapi.NewCheck(actor), VFSID: vfsID}), read},
		"VFS write":   {authority.Authorize(ctx, &vfsapi.WriteAction{Check: authapi.NewCheck(actor), VFSID: vfsID}), write},
	} {
		if c.got != c.want {
			t.Errorf("%v for %s: authorized %v; want %v", action, who, c.got, c.want)
		}
	}
}

// TestReadsByRole: the user reads and writes every VFS. A manager and a
// trusted member read objects and every VFS, and write none. A contract the
// user, a manager or a trusted member signs passes the reads it carries on to
// its subject through the trusted member role, the VFS read for the VFS it
// lists alone. The write passes on from the user alone, for the VFS its
// contract lists. A member and an outsider read nothing, and a member's
// contract carries nothing.
func TestReadsByRole(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := authWalk(t, userID, nodeID)
	privileged, trusted, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	outsider, vfsID := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, privileged, time.Hour, managerRole)
	seedMember(t, authority, userID, trusted, time.Hour, trustedRole)
	seedMember(t, authority, userID, member, time.Hour)
	seedMember(t, authority, astral.GenerateIdentity(), outsider, time.Hour, managerRole)
	ofUser, ofManager, ofTrusted, ofMember := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	indexReads(t, authority, userID, ofUser, vfsID, 0)
	indexReads(t, authority, privileged, ofManager, vfsID, 0)
	indexReads(t, authority, trusted, ofTrusted, vfsID, 0)
	indexReads(t, authority, member, ofMember, vfsID, 0)

	checkReads(t, authority, "the user", userID, vfsID, true, true, true)
	checkReads(t, authority, "a manager", privileged, vfsID, true, true, false)
	checkReads(t, authority, "a trusted member", trusted, vfsID, true, true, false)
	checkReads(t, authority, "a member", member, vfsID, false, false, false)
	checkReads(t, authority, "a manager of another user's swarm", outsider, vfsID, false, false, false)
	checkReads(t, authority, "the subject of the user's permits", ofUser, vfsID, true, true, true)
	checkReads(t, authority, "the subject of the user's permits, on a VFS they do not list", ofUser, astral.GenerateIdentity(), true, false, false)
	checkReads(t, authority, "the subject of a manager's permits", ofManager, vfsID, true, true, false)
	checkReads(t, authority, "the subject, on a VFS its permits do not list", ofManager, astral.GenerateIdentity(), true, false, false)
	checkReads(t, authority, "the subject of a trusted member's permits", ofTrusted, vfsID, true, true, false)
	checkReads(t, authority, "the subject of a member's permits", ofMember, vfsID, false, false, false)
}

// TestUserWritePassesDownOneChain: a write the user lends to a host, delegable
// one hop, passes on to the app the host names and to nobody the app names. A
// delegable write contract of this node, a manager, a trusted member or a member gives
// its subject no write.
func TestUserWritePassesDownOneChain(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := authWalk(t, userID, nodeID)
	host, app, other, vfsID := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, host, time.Hour)
	indexReads(t, authority, userID, host, vfsID, 1)
	indexReads(t, authority, host, app, vfsID, 0)
	indexReads(t, authority, app, other, vfsID, 0)

	writes := func(actor, vfs *astral.Identity) bool {
		return authority.Authorize(astral.NewContext(nil), &vfsapi.WriteAction{Check: authapi.NewCheck(actor), VFSID: vfs})
	}
	if !writes(host, vfsID) || !writes(app, vfsID) {
		t.Error("the host or its app may not write the VFS the user lent; want both to")
	}
	if writes(app, astral.GenerateIdentity()) {
		t.Error("the app writes a VFS the user did not lend")
	}
	if writes(other, vfsID) {
		t.Error("the app passed the write on")
	}

	manager, trusted, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, nodeID, time.Hour, managerRole)
	seedMember(t, authority, userID, manager, time.Hour, managerRole)
	seedMember(t, authority, userID, trusted, time.Hour, trustedRole)
	seedMember(t, authority, userID, member, time.Hour)
	for name, issuer := range map[string]*astral.Identity{
		"this node": nodeID, "a manager": manager, "a trusted member": trusted, "a member": member,
	} {
		subject := astral.GenerateIdentity()
		indexReads(t, authority, issuer, subject, vfsID, 1)
		if writes(subject, vfsID) {
			t.Errorf("the subject of a contract of %s writes the VFS", name)
		}
	}
}

// TestTheUserIssuesFourActions: of the actions the module has a row for, the
// user passes on by contract the three reads of a trusted member and the VFS
// write. Every other row answers for the user as the caller alone.
func TestTheUserIssuesFourActions(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := authWalk(t, userID, nodeID)

	issued := map[string]bool{}
	for _, h := range mod.Authorizers() {
		action, ok := astral.New(h.ActionType()).(authapi.Authorizable)
		if !ok {
			t.Fatalf("%v is no action", h.ActionType())
		}
		if _, role := action.(authapi.Role); role {
			continue
		}
		action.SetActor(userID)
		if authority.AuthorizeIssuer(astral.NewContext(nil), action) {
			issued[h.ActionType()] = true
		}
	}
	want := map[string]bool{
		readObjectType: true, searchObjectType: true,
		vfsapi.ReadAction{}.ObjectType(): true, vfsapi.WriteAction{}.ObjectType(): true,
	}
	if !maps.Equal(issued, want) {
		t.Errorf("the user issues %v; want %v", issued, want)
	}
}

// TestTrustedMemberReadsRepositoryObjects: the user, a trusted member and a
// manager read and search repository objects; a member, an expelled trusted
// member, a lapsed trusted member and an outsider do not.
func TestTrustedMemberReadsRepositoryObjects(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := authWalk(t, userID, nodeID)
	privileged, trusted, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	expelled, lapsed, outsider := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, privileged, time.Hour, managerRole)
	seedMember(t, authority, userID, trusted, time.Hour, trustedRole)
	seedMember(t, authority, userID, member, time.Hour)
	seedMember(t, authority, userID, expelled, time.Hour, trustedRole)
	seedMember(t, authority, userID, lapsed, -time.Minute, trustedRole)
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
		{"a trusted member whose membership lapsed", lapsed, false},
		{"an outsider", outsider, false},
	} {
		read := authority.Authorize(ctx, &objectsapi.ReadObjectAction{Check: authapi.NewCheck(c.id), ObjectID: object})
		search := authority.Authorize(ctx, &objectsapi.SearchObjectAction{Check: authapi.NewCheck(c.id), ObjectID: object})
		if read != c.want || search != c.want {
			t.Errorf("%s: read %v, search %v; want %v", c.name, read, search, c.want)
		}
	}
}
