package apphost_test

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	apphostsrc "github.com/astralp2p/astrald/mod/apphost/src"
	authmod "github.com/astralp2p/astrald/mod/auth"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
)

// registerOn calls apphost.register on n with the nonce, as a local caller,
// and returns the access token it answers.
func registerOn(t *testing.T, n *nodetest.Node, nonce string) *apphost.AccessToken {
	t.Helper()
	return receiveToken(t, n, startRegister(n, nonce))
}

// registration is the answer of one apphost.register call.
type registration struct {
	token *apphost.AccessToken
	err   error
}

// startRegister calls apphost.register on n with the nonce, as a local
// caller, and returns the channel that receives its answer.
func startRegister(n *nodetest.Node, nonce string) <-chan registration {
	answer := make(chan registration, 1)
	go func() {
		token, err := register(n, nonce)
		answer <- registration{token: token, err: err}
	}()
	return answer
}

// register calls apphost.register on n with the nonce, as a local caller,
// and returns the access token it answers.
func register(n *nodetest.Node, nonce string) (*apphost.AccessToken, error) {
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	ch, err := core.NewClientAs(n.Node, n.Identity()).WithTarget(n.Identity()).
		QueryChannel(ctx, apphost.MethodRegister, query.Args{"nonce": nonce})
	if err != nil {
		return nil, err
	}
	defer ch.Close()

	if err = ch.Send(&apphost.RegisterRequest{Name: "app"}); err != nil {
		return nil, err
	}
	var token *apphost.AccessToken
	err = ch.Switch(channel.Expect(&token), channel.PassErrors, channel.WithContext(ctx))
	return token, err
}

// receiveToken returns the access token apphost.register on n answers.
func receiveToken(t *testing.T, n *nodetest.Node, answer <-chan registration) *apphost.AccessToken {
	t.Helper()
	r := <-answer
	if r.err != nil || r.token == nil {
		t.Fatalf("apphost.register on %v answered %v, %v; want an access token", n.Identity(), r.token, r.err)
	}
	return r.token
}

// awaitPending waits until n holds a registration request that n filed, and
// returns its entry ID once watch has passed with no answer on answer.
func awaitPending(t *testing.T, n *nodetest.Node, answer <-chan registration, watch time.Duration) *astral.ObjectID {
	t.Helper()
	var id *astral.ObjectID
	nodetest.WaitFor(t, "the set holds the registration request", func() bool {
		_ = userOf(n).SwarmEach(astral.NewContext(nil), func(eid *astral.ObjectID, obj astral.Object) bool {
			if r, ok := obj.(*apphost.SignedRegisterIdentityRequest); ok && r.FiledBy.IsEqual(n.Identity()) {
				id = eid
			}
			return id == nil
		})
		return id != nil
	})
	select {
	case r := <-answer:
		t.Fatalf("apphost.register on %v answered %v, %v before an approval", n.Identity(), r.token, r.err)
	case <-time.After(watch):
	}
	return id
}

// registeredApps returns the number of apps n minted for a registration
// request: the hosted_app contracts n issued that name a request.
func registeredApps(t *testing.T, n *nodetest.Node) (count int) {
	t.Helper()
	list, err := n.Modules().Find("auth").(authmod.Module).SignedContracts().
		WithIssuer(n.Identity()).WithAction(&apphost.HostedAppAction{}).Find(astral.NewContext(nil))
	if err != nil {
		t.Fatalf("find the hosted_app contracts of %v: %v", n.Identity(), err)
	}
	for _, sc := range list {
		if sc.RequestID != nil {
			count++
		}
	}
	return count
}

// TestRegisteredAppHoldsHostedAppContract: a registration gives the app one
// contract: Issuer the node, Subject the app, one hosted_app permit with
// Delegation 0 and no constraints, valid for RegisterDuration, signed by both
// parties (child 10).
func TestRegisteredAppHoldsHostedAppContract(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	n.Bootstrap("")
	token := registerOn(t, n, "")
	authority := n.Modules().Find("auth").(authmod.Module)

	list, err := authority.SignedContracts().WithSubject(token.Identity).Find(astral.NewContext(nil))
	if err != nil || len(list) != 1 {
		t.Fatalf("contracts to the app %v: %d, %v; want one", token.Identity, len(list), err)
	}
	sc := list[0]
	if !sc.Issuer.IsEqual(n.Identity()) || !apphostmod.IsHostedAppContract(sc.Contract) {
		t.Fatalf("the app holds %v from %v; want one hosted_app contract from %v", sc.Permits, sc.Issuer, n.Identity())
	}
	if err := authority.VerifyContract(sc); err != nil {
		t.Fatalf("verify both signatures: %v", err)
	}
	want := time.Now().Add(apphostsrc.RegisterDuration)
	if got := sc.ExpiresAt.Time(); got.Before(want.Add(-time.Hour)) || got.After(want) {
		t.Fatalf("the contract expires at %v; want about %v", got, want)
	}
}

// TestRegisterTwiceWithOneNonceIsOneAppAcrossRestart: the node of the user
// approves its own registration and answers a token. After a restart, a call
// with the same nonce re-attaches to the request and receives a token of the
// same app, and the node has minted one app.
func TestRegisterTwiceWithOneNonceIsOneAppAcrossRestart(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	n.Bootstrap("")
	first := registerOn(t, n, "k7m2q5x9r3v4n8p1w6c0h2j5t9")

	n.Restart()
	second := registerOn(t, n, "k7m2q5x9r3v4n8p1w6c0h2j5t9")

	if !second.Identity.IsEqual(first.Identity) || second.Token == first.Token {
		t.Fatalf("the calls received tokens of %v and %v; want two tokens of one app", first.Identity, second.Identity)
	}
	if got := registeredApps(t, n); got != 1 {
		t.Fatalf("%v minted %d apps; want 1", n.Identity(), got)
	}
}

// TestUnclaimedNodeSelfApprovesAndTheClaimAddsTheApp: a node no user has
// claimed, with register_self_approve on, answers apphost.register with a
// token of an app it mints with no request. The claim adds the app's
// contract to SwarmState.
func TestUnclaimedNodeSelfApprovesAndTheClaimAddsTheApp(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_self_approve: true\n"})
	token := registerOn(t, n, "")

	n.Bootstrap("")
	nodetest.WaitFor(t, "SwarmState holds the contract of the app", func() bool {
		found := false
		_ = userOf(n).SwarmEach(astral.NewContext(nil), func(_ *astral.ObjectID, obj astral.Object) bool {
			sc, ok := obj.(*auth.SignedContract)
			found = ok && sc.Issuer.IsEqual(n.Identity()) && sc.Subject.IsEqual(token.Identity) && sc.RequestID == nil
			return !found
		})
		return found
	})
}

// TestSelfApproveSwitchOffWaitsForAnswer: on a Member host with
// register_self_approve off, apphost.register files its request and waits,
// and the host approves nothing itself. Once the user approves the request,
// the call receives a token of the app the result names.
func TestSelfApproveSwitchOffWaitsForAnswer(t *testing.T) {
	n, key := runMemberHost(t, "register_self_approve: false\n")

	answer := startRegister(n, "")
	id := awaitPending(t, n, answer, 300*time.Millisecond)
	if got := approvalsBy(t, n, id, n.Identity(), 0); got != 0 {
		t.Fatalf("%v holds %d of its Approvals of %v; want none", n.Identity(), got, id)
	}

	approval := user.NewApproval(secp256k1.Identity(secp256k1.PublicKey(key)), id)
	sig, err := secp256k1sig.SignASN1(key, approval.SignableHash())
	if err != nil {
		t.Fatalf("sign the Approval as the user: %v", err)
	}
	swarmAdd(t, n, &user.SignedApproval{Approval: approval, IssuerSig: sig})

	token := receiveToken(t, n, answer)
	if app := awaitResult(t, n, id).Subject; !token.Identity.IsEqual(app) {
		t.Fatalf("answered a token of %v; want the app %v of the result", token.Identity, app)
	}
}

// TestRegisterOnMemberHostSwitchDefaultWaitsForManageSwarmApproval: Member
// host b, with register_self_approve in its default state and no override in
// its config, files the request of apphost.register as a
// mod.apphost.signed_register_identity_request and waits, and approves
// nothing itself. Once ManageSwarm node a, which carried b's join and stopped,
// runs again, a approves the request, and the call receives a token of the
// app b minted for it. b's auth allows a the ApproveAppRegistrationAction of
// api/apphost on the request.
func TestRegisterOnMemberHostSwitchDefaultWaitsForManageSwarmApproval(t *testing.T) {
	userKey := secp256k1.New()
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	ma := claimWithKey(t, a, userKey)
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	join(t, b, a, userKey)
	a.Stop()

	answer := startRegister(b, "")
	id := awaitPending(t, b, answer, 300*time.Millisecond)
	if got := approvalsBy(t, b, id, b.Identity(), 0); got != 0 {
		t.Fatalf("%v holds %d of its Approvals of %v; want none", b.Identity(), got, id)
	}
	// why the literal: it pins the wire name of the entry the set holds.
	const registrationType = "mod.apphost.signed_register_identity_request"
	if entry, ok := userOf(b).SwarmGet(id); !ok || entry.ObjectType() != registrationType {
		t.Fatalf("the set of %v holds %v as %v; want a %v", b.Identity(), id, entry, registrationType)
	}

	a.Restart()
	a.AddEndpoint(b)
	b.AddEndpoint(a)
	swarmAdd(t, b, ma)

	token := receiveToken(t, b, answer)
	app := awaitResult(t, b, id)
	if !token.Identity.IsEqual(app.Subject) {
		t.Fatalf("answered a token of %v; want the app %v of the result", token.Identity, app.Subject)
	}
	if got := approvalsBy(t, b, id, a.Identity(), 0); got != 1 {
		t.Fatalf("%v holds %d Approvals of %v by %v; want 1", b.Identity(), got, id, a.Identity())
	}
	approve := &apphost.ApproveAppRegistrationAction{Action: auth.NewAction(a.Identity()), RequestID: id}
	if !b.Modules().Find("auth").(authmod.Module).Authorize(astral.NewContext(nil), approve) {
		t.Fatalf("auth of %v refuses %v of %v to %v; want it allowed", b.Identity(), approve.ObjectType(), id, a.Identity())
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
