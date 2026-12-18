package vfs_test

import (
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
)

// note: the storage tests cover the criteria of the ticket that moves objects, indexing, fs and vfs to the new
// actions and authorizers.go: https://wiki.satforge.dev/doc/move-objects-indexing-fs-and-vfs-to-the-new-actions-and-authorizersgo-VKrn5qYzyH

// identity returns a new identity whose key the node holds, so the node signs for it.
func (a *acceptanceNode) identity() *astral.Identity {
	a.t.Helper()

	key := secp256k1.New()
	if _, err := a.objects().Store(a.ctx, a.objects().WriteDefault(), key); err != nil {
		a.t.Fatalf("store a key: %v", err)
	}
	return secp256k1.Identity(secp256k1.PublicKey(key))
}

// grant signs contract with the keys the node holds and indexes it.
func (a *acceptanceNode) grant(contract *authapi.Contract) {
	a.t.Helper()

	signed := &authapi.SignedContract{Contract: contract}
	if err := a.auth().SignContract(a.ctx, signed); err != nil {
		a.t.Fatalf("sign: %v", err)
	}
	if err := a.auth().IndexContract(a.ctx, signed); err != nil {
		a.t.Fatalf("index: %v", err)
	}
}

// member returns a new identity the user admits to the swarm with roles.
func (a *acceptanceNode) member(userID *astral.Identity, roles ...string) *astral.Identity {
	a.t.Helper()

	id := a.identity()
	contract, err := userapi.NewMembership(userID, id, nil, astral.Time(time.Now().Add(time.Hour)), roles...)
	if err != nil {
		a.t.Fatalf("new membership: %v", err)
	}
	a.grant(contract)
	return id
}

// refused reports whether a call answered an error.
func refused(answer astral.Object, err error) bool {
	return err != nil || isError(answer)
}

// TestAcceptanceRepositoryObjectReaders (criterion 2): a repository object is read by the node, its user, and
// members holding the manager or the trusted-member role, and by no other swarm member.
func TestAcceptanceRepositoryObjectReaders(t *testing.T) {
	a := startAcceptanceNode(t)
	userID := a.claim()
	id := a.commit(objectsapi.RepoLocal, []byte("a repository object"))

	readers := map[string]*astral.Identity{
		"node":           a.nodeID(),
		"user":           userID,
		"manager":        a.member(userID, userapi.SwarmManagerRole{}.ObjectType()),
		"trusted member": a.member(userID, userapi.SwarmTrustedMemberRole{}.ObjectType()),
	}
	for name, caller := range readers {
		if content, err := a.readRaw(a.as(caller), "objects.read", query.Args{"id": id}); err != nil || string(content) != "a repository object" {
			t.Errorf("objects.read by the %v = %q, %v", name, content, err)
		}
	}

	for name, caller := range map[string]*astral.Identity{"member": a.member(userID), "stranger": astral.GenerateIdentity()} {
		if content, err := a.readRaw(a.as(caller), "objects.read", query.Args{"id": id}); err == nil {
			t.Errorf("objects.read by a %v answered %q; want a rejection", name, content)
		}
	}
}

// TestAcceptanceAReadClauseChangesNothing (criterion 3): a trusted member and the holder of a read clause from the
// user read an object, and are refused objects.store, objects.delete, objects.purge, objects.new_mem and
// objects.remove_repository; the object stays.
func TestAcceptanceAReadClauseChangesNothing(t *testing.T) {
	a := startAcceptanceNode(t)
	userID := a.claim()
	id := a.commit(objectsapi.RepoLocal, []byte("kept"))

	holder := a.identity()
	a.grant(&authapi.Contract{
		Issuer:    userID,
		Subject:   holder,
		Clauses:   []*authapi.Clause{{Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	})

	for name, caller := range map[string]*astral.Identity{
		"trusted member": a.member(userID, userapi.SwarmTrustedMemberRole{}.ObjectType()),
		"holder":         holder,
	} {
		c := a.as(caller)
		if content, err := a.readRaw(c, "objects.read", query.Args{"id": id}); err != nil || string(content) != "kept" {
			t.Errorf("objects.read by the %v = %q, %v", name, content, err)
		}

		for method, args := range map[string]query.Args{
			"objects.store":             {"repo": objectsapi.RepoLocal},
			"objects.delete":            {"repo": objectsapi.RepoLocal, "id": id},
			"objects.purge":             {"repo": objectsapi.RepoLocal},
			"objects.new_mem":           {"name": "scratch"},
			"objects.remove_repository": {"name": objectsapi.RepoLocal},
		} {
			answer, err := a.call(c, method, args)
			expectError(t, method+" by the "+name, answer, err, authapi.ErrNotPermitted)
		}
	}

	if !a.contains(objectsapi.RepoLocal, id) {
		t.Error("the object is gone after the refusals")
	}
}

// TestAcceptanceUserReadsAndWritesEveryVFS (criterion 5): the user reads and writes the VFS of an app and manages
// VFSes; the manager's part is TestAcceptanceManagerReadsButDoesNotChangeEveryVFS.
func TestAcceptanceUserReadsAndWritesEveryVFS(t *testing.T) {
	a := startAcceptanceNode(t)
	userID := a.claim()
	app := a.registerApp()
	a.mustWrite(app.client, "/a.txt", []byte("hello"))
	c := a.as(userID)

	if content, err := a.readRaw(c, "vfs.read", query.Args{"vfs": app.id, "path": "/a.txt"}); err != nil || string(content) != "hello" {
		t.Errorf("vfs.read by the user = %q, %v; want hello", content, err)
	}
	answer, err := a.write(c, query.Args{"vfs": app.id, "path": "/b.txt"}, []byte("x"))
	expectEntry(t, "vfs.write by the user", answer, err)
	if answer, err = a.call(c, "vfs.volumes", nil); refused(answer, err) {
		t.Errorf("vfs.volumes by the user answered %#v, %v", answer, err)
	}
}

// TestAcceptanceContainsPassesWhereFindPasses (criterion 6): objects.contains and objects.find answer the same set
// of callers for a file of an app's VFS.
func TestAcceptanceContainsPassesWhereFindPasses(t *testing.T) {
	a := startAcceptanceNode(t)
	userID := a.claim()
	app, other := a.registerApp(), a.registerApp()
	file := a.mustWrite(app.client, "/f.txt", []byte("found"))

	passes := map[string]bool{
		"node": true, "user": true, "manager": true, "trusted member": true, "app": true,
		"member": false, "other app": false, "stranger": false,
	}
	callers := map[string]*astral.Identity{
		"node":           a.nodeID(),
		"user":           userID,
		"manager":        a.member(userID, userapi.SwarmManagerRole{}.ObjectType()),
		"trusted member": a.member(userID, userapi.SwarmTrustedMemberRole{}.ObjectType()),
		"app":            app.id,
		"member":         a.member(userID),
		"other app":      other.id,
		"stranger":       astral.GenerateIdentity(),
	}
	for name, caller := range callers {
		c := a.as(caller)
		contains := !refused(a.call(c, "objects.contains", query.Args{"repo": objectsapi.RepoLocal, "id": &file.ID}))
		find := !refused(a.call(c, "objects.find", query.Args{"id": &file.ID}))
		if contains != find || contains != passes[name] {
			t.Errorf("the %v: objects.contains passes %v, objects.find passes %v; want both %v", name, contains, find, passes[name])
		}
	}
}
