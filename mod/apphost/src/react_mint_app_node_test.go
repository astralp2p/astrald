package apphost_test

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/mod/objects"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// membership returns the Membership of the node with the identity subject in
// the swarm of the user key, signed by the user.
func membership(t *testing.T, key *cryptoapi.PrivateKey, subject *astral.Identity) *authapi.SignedContract {
	t.Helper()
	userID := secp256k1api.Identity(secp256k1api.PublicKey(key))
	c, err := userapi.NewMembership(userID, subject, nil, astral.Time(time.Now().Add(usermod.DefaultContractValidity)))
	if err != nil {
		t.Fatalf("new membership: %v", err)
	}
	sig, err := secp256k1mod.SignASN1(key, c.SignableHash())
	if err != nil {
		t.Fatalf("sign as the user: %v", err)
	}
	return &authapi.SignedContract{Contract: c, IssuerSig: sig}
}

// claimWithKey claims n for the user of key with user.bootstrap in key mode,
// and returns the claim Membership. n indexes key as a software key and signs
// the claim as the user through it.
//
// why key mode: the test signs entries of the swarm with the user key, and no
// word derives a key the test generates.
func claimWithKey(t *testing.T, n *nodetest.Node, key *cryptoapi.PrivateKey) *authapi.SignedContract {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	objects := n.Modules().Find("objects").(objects.Module)
	if _, err := objects.Store(ctx, objects.WriteDefault(), key); err != nil {
		t.Fatalf("store the user key on %v: %v", n.Identity(), err)
	}
	if err := n.Modules().Find(cryptomod.ModuleName).(cryptomod.Module).AddToIndex(key); err != nil {
		t.Fatalf("index the user key on %v: %v", n.Identity(), err)
	}

	userID := secp256k1api.Identity(secp256k1api.PublicKey(key))
	ch, err := core.NewClientAs(n.Node, n.Identity()).WithTarget(n.Identity()).
		QueryChannel(ctx, userapi.OpBootstrap, query.Args{"key": userID.String()})
	if err != nil {
		t.Fatalf("user.bootstrap on %v: %v", n.Identity(), err)
	}
	defer ch.Close()
	var result *userapi.BootstrapResult
	if err = ch.Switch(channel.Expect(&result), channel.PassErrors, channel.WithContext(ctx)); err != nil {
		t.Fatalf("user.bootstrap with the key of %v on %v: %v", userID, n.Identity(), err)
	}

	info, err := n.User(n.Identity()).Info(ctx)
	if err != nil || info.Contract == nil || !info.Contract.Issuer.IsEqual(userID) {
		t.Fatalf("%v after the claim: %v, %v; want the claim of %v", n.Identity(), info, err, userID)
	}
	return info.Contract
}

// join makes n a member of the swarm of carrier through user.join, and
// returns its membership. The test signs the membership with the user key and
// n signs it as the subject before the call, and the set of carrier holds it,
// so carrier hands it over as it does to a joiner the user approved while it
// was away.
func join(t *testing.T, n, carrier *nodetest.Node, key *cryptoapi.PrivateKey) *authapi.SignedContract {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	m := membership(t, key, n.Identity())
	if _, err := n.Modules().Find(authmod.ModuleName).(authmod.Module).SignSubject(ctx, m); err != nil {
		t.Fatalf("%v signs its membership: %v", n.Identity(), err)
	}
	swarmAdd(t, carrier, m)

	n.AddEndpoint(carrier)
	if _, err := n.User(n.Identity()).Join(ctx, carrier.Identity().String(), ""); err != nil {
		t.Fatalf("%v joins %v: %v", n.Identity(), carrier.Identity(), err)
	}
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
func awaitResult(t *testing.T, n *nodetest.Node, req *astral.ObjectID) *authapi.SignedContract {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	res, err := userOf(n).SwarmAwait(ctx, req, nil)
	sc, ok := res.(*authapi.SignedContract)
	if err != nil || !ok {
		t.Fatalf("%v holds no result of %v: %v, %v", n.Identity(), req, res, err)
	}
	return sc
}

// appsMinted returns the number of hosting contracts from n that name the
// request req in the auth index of n.
func appsMinted(t *testing.T, n *nodetest.Node, req *astral.ObjectID) (count int) {
	t.Helper()
	list, err := n.Modules().Find("auth").(authmod.Module).SignedContracts().
		WithIssuer(n.Identity()).WithAction(&apphost.HostedIdentityRole{}).Find(astral.NewContext(nil))
	if err != nil {
		t.Fatalf("find the hosting contracts of %v: %v", n.Identity(), err)
	}
	for _, sc := range list {
		if sc.RequestID != nil && sc.RequestID.IsEqual(req) {
			count++
		}
	}
	return count
}

// TestReactorMintsOnceAcrossRestart: the node of the user, which approves its
// own registration while register_self_approve is on, mints the app once, and
// after a restart its reactor mints no second app.
//
// why the second request: a pass reads the requests in insertion order and
// adds its entries in that order, so once the second app is minted, a pass
// after the restart has read the first request.
func TestReactorMintsOnceAcrossRestart(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_self_approve: true\n"})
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
// mints nothing. Once Privileged node a runs again and approves through
// user.answer_request, b mints the app once, and the contract names the
// request.
//
// why c is no node: only its key signs, and b admits c's Approval on the
// membership alone.
// why a stops after b's join until c's Approval: b reads c's Approval while
// no node that may approve is reachable.
func TestMemberHostMintsOnPrivilegedApprovalOnly(t *testing.T) {
	userKey, cKey := secp256k1api.New(), secp256k1api.New()
	cID := secp256k1api.Identity(secp256k1api.PublicKey(cKey))

	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	ma := claimWithKey(t, a, userKey)
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	join(t, b, a, userKey)
	a.Stop()

	mc := membership(t, userKey, cID)
	var err error
	if mc.SubjectSig, err = secp256k1mod.SignASN1(cKey, mc.SignableHash()); err != nil {
		t.Fatalf("sign as c: %v", err)
	}
	swarmAdd(t, b, mc)

	id := fileRegistration(t, b, "app")
	forged := userapi.NewApproval(cID, id)
	sig, err := secp256k1mod.SignASN1(cKey, forged.SignableHash())
	if err != nil {
		t.Fatalf("sign the Approval as c: %v", err)
	}
	swarmAdd(t, b, &userapi.SignedApproval{Approval: forged, IssuerSig: sig})
	if got := approvalsBy(t, b, id, cID, 300*time.Millisecond); got != 1 {
		t.Fatalf("%v holds %d Approvals of %v by c; want 1", b.Identity(), got, id)
	}
	if got := appsMinted(t, b, id); got != 0 {
		t.Fatalf("%v minted %d apps for %v on the Approval of c; want none", b.Identity(), got, id)
	}

	a.Restart()
	a.AddEndpoint(b)
	b.AddEndpoint(a)
	swarmAdd(t, b, ma)
	nodetest.WaitFor(t, "a holds the request", func() bool {
		_, ok := userOf(a).SwarmGet(id)
		return ok
	})
	answerAsNode(t, a, id)

	awaitApproval(t, b, id, a.Identity())
	app := awaitResult(t, b, id)
	if !app.Issuer.IsEqual(b.Identity()) || app.Subject.IsEqual(b.Identity()) || app.RequestID == nil || !app.RequestID.IsEqual(id) {
		t.Fatalf("%v minted a contract from %v to %v for %v; want from %v to a new app for %v",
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
