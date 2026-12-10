package apphost_test

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// membership returns the membership at tier of the node with the identity
// subject in the swarm of the user key, signed by the user.
func membership(t *testing.T, key *crypto.PrivateKey, subject *astral.Identity, tier user.Tier) *auth.SignedContract {
	t.Helper()
	userID := secp256k1.Identity(secp256k1.PublicKey(key))
	c, err := user.NewMembership(userID, subject, tier, nil, usermod.DefaultContractValidity)
	if err != nil {
		t.Fatalf("new membership: %v", err)
	}
	sig, err := secp256k1sig.SignASN1(key, c.SignableHash())
	if err != nil {
		t.Fatalf("sign as the user: %v", err)
	}
	return &auth.SignedContract{Contract: c, IssuerSig: sig}
}

// activeContractSetter is the user module with the method that sets the active
// contract.
type activeContractSetter interface {
	SetActiveContract(*auth.SignedContract) error
}

// claim claims n as a node at tier in the swarm of the user key and returns
// its membership, signed by both parties. It returns once the SwarmState of n
// holds the membership.
//
// why SetActiveContract: the test holds the user key and n signs as the
// subject itself, so the membership is complete before n activates it, and no
// op activates a membership it is handed.
func claim(t *testing.T, n *nodetest.Node, key *crypto.PrivateKey, tier user.Tier) *auth.SignedContract {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	m := membership(t, key, n.Identity(), tier)
	if _, err := n.Modules().Find(authmod.ModuleName).(authmod.Module).SignSubject(ctx, m); err != nil {
		t.Fatalf("%v signs its membership as %v: %v", n.Identity(), tier, err)
	}
	if err := userOf(n).(activeContractSetter).SetActiveContract(m); err != nil {
		t.Fatalf("claim %v as %v: %v", n.Identity(), tier, err)
	}
	id, err := astral.ResolveObjectID(m)
	if err != nil {
		t.Fatalf("resolve the ID of the membership: %v", err)
	}
	nodetest.WaitFor(t, "the swarm state of the claimed node holds its membership", func() bool {
		_, ok := userOf(n).SwarmGet(id)
		return ok
	})
	return m
}

// swarmAdd adds obj to the SwarmState of n.
func swarmAdd(t *testing.T, n *nodetest.Node, obj astral.Object) *astral.ObjectID {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	id, err := userOf(n).SwarmAdd(ctx, obj)
	if err != nil {
		t.Fatalf("add %v to the set of %v: %v", obj.ObjectType(), n.Identity(), err)
	}
	return id
}

// awaitResult waits until n holds the result of the request req, and returns
// it.
func awaitResult(t *testing.T, n *nodetest.Node, req *astral.ObjectID) *auth.SignedContract {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	res, err := userOf(n).SwarmAwait(ctx, req, nil)
	sc, ok := res.(*auth.SignedContract)
	if err != nil || !ok {
		t.Fatalf("%v holds no result of %v: %v, %v", n.Identity(), req, res, err)
	}
	return sc
}

// appsMinted returns the number of RelayFor contracts to n that name the
// request req in the auth index of n.
func appsMinted(t *testing.T, n *nodetest.Node, req *astral.ObjectID) (count int) {
	t.Helper()
	list, err := n.Modules().Find("auth").(authmod.Module).SignedContracts().
		WithSubject(n.Identity()).WithAction(&nodes.RelayForAction{}).Find(astral.NewContext(nil))
	if err != nil {
		t.Fatalf("find the relay contracts of %v: %v", n.Identity(), err)
	}
	for _, sc := range list {
		if sc.RequestID != nil && sc.RequestID.IsEqual(req) {
			count++
		}
	}
	return count
}

// TestReactorMintsOnceAcrossRestart: the node of the user, which approves its
// own registration, mints the app once, and after a restart its reactor mints
// no second app.
//
// why the second request: a pass reads the requests in insertion order and
// adds its entries in that order, so once the second app is minted, a pass
// after the restart has read the first request.
func TestReactorMintsOnceAcrossRestart(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	n.Bootstrap("")
	first := fileRegistration(t, n, "first")
	awaitResult(t, n, first)

	n.Restart()
	second := fileRegistration(t, n, "second")
	awaitResult(t, n, second)

	if got := appsMinted(t, n, first); got != 1 {
		t.Fatalf("%v minted %d apps for %v; want 1", n.Identity(), got, first)
	}
}

// TestMemberHostMintsOnPrivilegedApprovalOnly: Member host b, its switch in
// the default state, holds an Approval of its registration by Member c and
// mints nothing. Once Privileged node a joins and approves, b mints the app
// once, and the contract names the request.
//
// why c is no node: only its key signs, and b admits c's Approval on the
// membership alone.
// why a joins after c's Approval: a approves on its own as soon as the
// request reaches it.
func TestMemberHostMintsOnPrivilegedApprovalOnly(t *testing.T) {
	userKey, cKey := secp256k1.New(), secp256k1.New()
	cID := secp256k1.Identity(secp256k1.PublicKey(cKey))

	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	mb := claim(t, b, userKey, user.TierMember)
	mc := membership(t, userKey, cID, user.TierMember)
	var err error
	if mc.SubjectSig, err = secp256k1sig.SignASN1(cKey, mc.SignableHash()); err != nil {
		t.Fatalf("sign as c: %v", err)
	}
	swarmAdd(t, b, mc)

	id := fileRegistration(t, b, "app")
	forged := user.NewApproval(cID, id)
	sig, err := secp256k1sig.SignASN1(cKey, forged.SignableHash())
	if err != nil {
		t.Fatalf("sign the Approval as c: %v", err)
	}
	swarmAdd(t, b, &user.SignedApproval{Approval: forged, IssuerSig: sig})
	if got := approvalsBy(t, b, id, cID, 300*time.Millisecond); got != 1 {
		t.Fatalf("%v holds %d Approvals of %v by c; want 1", b.Identity(), got, id)
	}
	if got := appsMinted(t, b, id); got != 0 {
		t.Fatalf("%v minted %d apps for %v on the Approval of c; want none", b.Identity(), got, id)
	}

	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	ma := claim(t, a, userKey, user.TierPrivilegedMember)
	a.AddEndpoint(b)
	b.AddEndpoint(a)
	swarmAdd(t, a, mb)
	swarmAdd(t, b, ma)

	awaitApproval(t, b, id, a.Identity())
	app := awaitResult(t, b, id)
	if !app.Subject.IsEqual(b.Identity()) || app.Issuer.IsEqual(b.Identity()) || app.RequestID == nil || !app.RequestID.IsEqual(id) {
		t.Fatalf("%v minted a contract from %v to %v for %v; want from a new app to %v for %v",
			b.Identity(), app.Issuer, app.Subject, app.RequestID, b.Identity(), id)
	}

	// why the wait: every entry the mint adds runs another pass.
	time.Sleep(300 * time.Millisecond)
	if got := appsMinted(t, b, id); got != 1 {
		t.Fatalf("%v minted %d apps for %v; want 1", b.Identity(), got, id)
	}

	// why: a sync still running when the test ends can reach the nodes of
	// the next test (see the fixme in core/nodetest); the app's contract is
	// the last entry the test adds, and a pulls it from b.
	appID, err := astral.ResolveObjectID(app)
	if err != nil {
		t.Fatalf("resolve the ID of the app's contract: %v", err)
	}
	nodetest.WaitFor(t, "a holds the app's contract", func() bool {
		_, ok := userOf(a).SwarmGet(appID)
		return ok
	})
}
