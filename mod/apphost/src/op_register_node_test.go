package apphost_test

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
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
// request: the hosting contracts from n that name a request.
func registeredApps(t *testing.T, n *nodetest.Node) (count int) {
	t.Helper()
	list, err := n.Modules().Find("auth").(authmod.Module).SignedContracts().
		WithIssuer(n.Identity()).WithAction(&apphost.HostedIdentityRole{}).Find(astral.NewContext(nil))
	if err != nil {
		t.Fatalf("find the hosting contracts of %v: %v", n.Identity(), err)
	}
	for _, sc := range list {
		if sc.RequestID != nil {
			count++
		}
	}
	return count
}

// TestRegisterTwiceWithOneNonceIsOneAppAcrossRestart: the node of the user,
// with register_auto_approve on, approves its own registration and answers a
// token. After a restart, a call with the same nonce re-attaches to the
// request and receives a token of the same app, and the node has minted one
// app.
func TestRegisterTwiceWithOneNonceIsOneAppAcrossRestart(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_auto_approve: true\n"})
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

// TestRegisterRefusesTheNonceOfADeletedTokenAcrossRestart: once
// apphost.delete_token deleted the token of an app, a call with the nonce of
// the app's request is declined, also after a restart, and the app holds no
// token.
func TestRegisterRefusesTheNonceOfADeletedTokenAcrossRestart(t *testing.T) {
	const nonce = "k7m2q5x9r3v4n8p1w6c0h2j5t9"
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_auto_approve: true\n"})
	n.Bootstrap("")
	token := registerOn(t, n, nonce)
	deleteToken(t, n, token)

	for _, when := range []string{"after the deletion", "after a restart"} {
		if again, err := register(n, nonce); !errors.Is(err, apphostmod.ErrRegistrationDeclined) {
			t.Fatalf("%v, the nonce received %v, %v; want %v", when, again, err, apphostmod.ErrRegistrationDeclined)
		}
		if when == "after the deletion" {
			n.Restart()
		}
	}

	tokens, err := n.Modules().Find("apphost").(interface {
		ListAccessTokens() ([]*apphost.AccessToken, error)
	}).ListAccessTokens()
	if err != nil {
		t.Fatalf("list the tokens: %v", err)
	}
	for _, held := range tokens {
		if held.Identity.IsEqual(token.Identity) {
			t.Fatalf("the app %v still holds a token", token.Identity)
		}
	}
	if got := registeredApps(t, n); got != 1 {
		t.Fatalf("%v minted %d apps; want 1", n.Identity(), got)
	}
}

// deleteToken deletes token with apphost.delete_token on n, as the node.
func deleteToken(t *testing.T, n *nodetest.Node, token *apphost.AccessToken) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	ch, err := core.NewClientAs(n.Node, n.Identity()).WithTarget(n.Identity()).
		QueryChannel(ctx, "apphost.delete_token", query.Args{"token": token.Token})
	if err != nil {
		t.Fatalf("query apphost.delete_token: %v", err)
	}
	defer ch.Close()
	if err = ch.Switch(channel.ExpectAck, channel.PassErrors, channel.WithContext(ctx)); err != nil {
		t.Fatalf("apphost.delete_token: %v", err)
	}
}

// TestUnclaimedNodeSelfApprovesAndTheAppStaysLocal: a node no user has
// claimed, with register_auto_approve on, answers apphost.register with a
// token of an app it mints with no request. The claim does not add the app's
// contract to SwarmState (operator, 2026-12-16).
func TestUnclaimedNodeSelfApprovesAndTheAppStaysLocal(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_auto_approve: true\n"})
	token := registerOn(t, n, "")

	n.Bootstrap("")
	_ = userOf(n).SwarmEach(astral.NewContext(nil), func(_ *astral.ObjectID, obj astral.Object) bool {
		if sc, ok := obj.(*authapi.SignedContract); ok && sc.Subject.IsEqual(token.Identity) {
			t.Errorf("SwarmState holds the contract of the app %v registered before the claim", token.Identity)
		}
		return true
	})
}

// TestSelfApproveSwitchOffWaitsForAnswer: on a Member host with
// register_auto_approve off, apphost.register files its request and waits,
// and the host approves nothing itself. Once the user approves the request,
// the call receives a token of the app the result names.
func TestSelfApproveSwitchOffWaitsForAnswer(t *testing.T) {
	n, key := runMemberHost(t, "register_auto_approve: false\n")

	answer := startRegister(n, "")
	id := awaitPending(t, n, answer, 300*time.Millisecond)
	if got := approvalsBy(t, n, id, n.Identity(), 0); got != 0 {
		t.Fatalf("%v holds %d of its Approvals of %v; want none", n.Identity(), got, id)
	}

	approval := user.NewApproval(secp256k1api.Identity(secp256k1api.PublicKey(key)), id)
	sig, err := secp256k1mod.SignASN1(key, approval.SignableHash())
	if err != nil {
		t.Fatalf("sign the Approval as the user: %v", err)
	}
	swarmAdd(t, n, &user.SignedApproval{Approval: approval, IssuerSig: sig})

	token := receiveToken(t, n, answer)
	if app := awaitResult(t, n, id).Subject; !token.Identity.IsEqual(app) {
		t.Fatalf("answered a token of %v; want the app %v of the result", token.Identity, app)
	}
}

// TestRegisterOnMemberHostSwitchDefaultWaitsForPrivilegedApproval: Member
// host b, with register_auto_approve in its default state and no override in
// its config, files the request of apphost.register and waits, and approves
// nothing itself. Once Privileged node a, which carried b's join and stopped,
// runs again and holds the request, a approves it through
// user.answer_request as the node, and the call receives a token of the app b
// minted for it.
func TestRegisterOnMemberHostSwitchDefaultWaitsForPrivilegedApproval(t *testing.T) {
	userKey := secp256k1api.New()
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

	a.Restart()
	a.AddEndpoint(b)
	b.AddEndpoint(a)
	swarmAdd(t, b, ma)
	nodetest.WaitFor(t, "a holds the request", func() bool {
		_, ok := userOf(a).SwarmGet(id)
		return ok
	})
	answerAsNode(t, a, id)

	token := receiveToken(t, b, answer)
	app := awaitResult(t, b, id)
	if !token.Identity.IsEqual(app.Subject) {
		t.Fatalf("answered a token of %v; want the app %v of the result", token.Identity, app.Subject)
	}
	if got := approvalsBy(t, b, id, a.Identity(), 0); got != 1 {
		t.Fatalf("%v holds %d Approvals of %v by %v; want 1", b.Identity(), got, id, a.Identity())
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
