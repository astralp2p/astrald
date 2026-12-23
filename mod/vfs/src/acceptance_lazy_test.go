package vfs_test

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
)

// newKey stores and indexes a new key on the node, which then signs as its identity, and returns the identity.
func (a *acceptanceNode) newKey() *astral.Identity {
	a.t.Helper()

	key := secp256k1.New()
	if _, err := a.objects().Store(a.ctx, a.objects().WriteDefault(), key); err != nil {
		a.t.Fatalf("store a key: %v", err)
	}

	return secp256k1.Identity(secp256k1.PublicKey(key))
}

// sign signs contract as both parties and indexes it.
func (a *acceptanceNode) sign(contract *authapi.Contract) {
	a.t.Helper()

	signed := &authapi.SignedContract{Contract: contract}
	if err := a.auth().SignContract(a.ctx, signed); err != nil {
		a.t.Fatalf("sign a contract: %v", err)
	}
	if err := a.auth().IndexContract(a.ctx, signed); err != nil {
		a.t.Fatalf("index a contract: %v", err)
	}
}

// TestAcceptanceFirstUseCreatesTheVFS: criterion 7. An app that registered without asking for a VFS writes to its own,
// and to a named one; nobody else's call creates one for it.
func TestAcceptanceFirstUseCreatesTheVFS(t *testing.T) {
	a := startAcceptanceNode(t)
	user := a.claim()
	app := a.registerAppWith(&apphost.RegisterRequest{Vfs: astral.NewBool(false)})

	answer, err := a.call(a.as(user), "vfs.statfs", query.Args{"vfs": app.id})
	expectError(t, "vfs.statfs by the user before the first use", answer, err, vfs.ErrNoSuchVFS)

	a.mustWrite(app.client, "/a.txt", []byte("hello"))
	expectStatfs(t, a, a.as(user), app.id, 1<<30, 1_000_000)

	answer, err = a.call(app.client, "vfs.mkdir", query.Args{"name": "photos", "path": "/2026"})
	expectAck(t, "vfs.mkdir in a VFS named photos", answer, err)
}

// TestAcceptanceSwarmCreatesItsVFSes: the user, and an app that another member of the swarm hosts and that calls over a
// link, create their own VFSes on this node. An app of a node outside the swarm does not.
func TestAcceptanceSwarmCreatesItsVFSes(t *testing.T) {
	a := startAcceptanceNode(t)
	user := a.claim()

	answer, err := a.call(a.as(user), "vfs.mkdir", query.Args{"path": "/user"})
	expectAck(t, "vfs.mkdir by the user", answer, err)

	member, outsider := a.newKey(), a.newKey()
	expires := astral.Time(time.Now().Add(time.Hour))
	membership, err := userapi.NewMembership(user, member, nil, expires)
	if err != nil {
		t.Fatalf("new membership: %v", err)
	}
	a.sign(membership)

	mkdirAsAppOf := func(host *astral.Identity) (astral.Object, error) {
		app := a.newKey()
		hosting := &authapi.SignedContract{Contract: &authapi.Contract{
			Issuer: host, Subject: app, ExpiresAt: expires,
			Clauses: []*authapi.Clause{{Type: astral.String8(apphost.HostedIdentityRole{}.ObjectType())}},
		}}
		if err := a.auth().SignContract(a.ctx, hosting); err != nil {
			t.Fatalf("sign a hosting contract: %v", err)
		}
		// note: the index may refuse the contract of a host outside the swarm.
		if err := a.auth().IndexContract(a.ctx, hosting); err != nil {
			t.Logf("index the hosting contract of %v: %v", host, err)
		}
		ch, err := a.fromNetwork(app, "vfs.mkdir", query.Args{"path": "/app"})
		if err != nil {
			return nil, err
		}
		return ch.Receive()
	}

	answer, err = mkdirAsAppOf(member)
	expectAck(t, "vfs.mkdir by an app of a member", answer, err)
	answer, err = mkdirAsAppOf(outsider)
	expectError(t, "vfs.mkdir by an app of an outsider", answer, err, vfs.ErrNotPermitted)
}
