package apphost_test

import (
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	usermod "github.com/astralp2p/astrald/mod/user"
)

func userOf(n *nodetest.Node) usermod.Module {
	return n.Modules().Find(usermod.ModuleName).(usermod.Module)
}

// fileRegistration adds to the SwarmState of n a registration request that n
// files and signs, and returns its entry ID.
//
// why the retry: the set admits the request once it holds the membership of
// n, which a claim adds on its own.
func fileRegistration(t *testing.T, n *nodetest.Node, name string) *astral.ObjectID {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	now := astral.Now()
	body := &apphostapi.RegisterIdentityRequest{
		FiledBy: n.Identity(), Name: astral.String8(name), FiledAt: now, Timeout: userapi.RequestDeadline(now),
	}
	sig, err := n.Modules().Find("crypto").(cryptomod.Module).Sign(ctx, secp256k1.FromIdentity(n.Identity()), body)
	if err != nil {
		t.Fatalf("sign the request as %v: %v", n.Identity(), err)
	}
	req := &apphostapi.SignedRegisterIdentityRequest{RegisterIdentityRequest: body, FiledBySig: sig}

	var id *astral.ObjectID
	nodetest.WaitFor(t, "the set admits the registration", func() bool {
		id, err = userOf(n).SwarmAdd(ctx, req)
		return err == nil
	})
	return id
}

// approvalsBy returns the number of Approvals of the request req by issuer
// that n holds once watch has passed.
//
// why the whole set and not SwarmAwait: a wait ends at the request's result,
// the contract of the app the host mints, and misses an Approval added after
// it.
func approvalsBy(t *testing.T, n *nodetest.Node, req *astral.ObjectID, issuer *astral.Identity, watch time.Duration) (count int) {
	t.Helper()
	time.Sleep(watch)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	refs, errp := n.User(n.Identity()).FollowSwarmState(ctx, false)
	for ref := range refs {
		obj, _ := userOf(n).SwarmGet(ref.ID)
		a, ok := obj.(*userapi.SignedApproval)
		if ok && a.Issuer.IsEqual(issuer) && a.RequestID != nil && a.RequestID.IsEqual(req) {
			count++
		}
	}
	if *errp != nil {
		t.Fatalf("list the set of %v: %v", n.Identity(), *errp)
	}
	return count
}

// awaitApproval waits until n holds an Approval of the request req by issuer.
func awaitApproval(t *testing.T, n *nodetest.Node, req *astral.ObjectID, issuer *astral.Identity) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	found := false
	_, err := userOf(n).SwarmAwait(ctx, req, func(answer astral.Object) {
		if a, ok := answer.(*userapi.SignedApproval); ok && a.Issuer.IsEqual(issuer) {
			found = true
			cancel()
		}
	})
	if !found {
		t.Fatalf("%v holds no Approval of %v by %v: %v", n.Identity(), req, issuer, err)
	}
}

// answerAsNode has n approve the request req through user.answer_request as
// the node.
func answerAsNode(t *testing.T, n *nodetest.Node, req *astral.ObjectID) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	if _, err := n.User(n.Identity()).AnswerRequest(ctx, req, true, "node"); err != nil {
		t.Fatalf("%v approves %v as the node: %v", n.Identity(), req, err)
	}
}

// runMemberHost runs a node with apphost config apphost that joined the
// swarm of a user whose key the test holds as a Member, and returns it with
// the key.
//
// why the carrier stops: it holds the user key and is Privileged, so with it
// stopped the host is the one node that could answer the host's requests.
func runMemberHost(t *testing.T, apphost string) (*nodetest.Node, *cryptoapi.PrivateKey) {
	t.Helper()
	key := secp256k1.New()
	carrier := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claimWithKey(t, carrier, key)
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": apphost})
	join(t, n, carrier, key)
	carrier.Stop()
	return n, key
}

// TestAnswerRequestOnMemberHostSwitchOffReportsNoPower: on a Member host with
// register_self_approve in its default state, off, user.answer_request
// refuses to approve the host's own registration as the node with "no power",
// for the host and for the user calling it, and the host holds no Approval of
// it. An app the host signs the answer action to may not call the op, since
// the host's rows for that action answer only for the host.
//
// why the user too: the host would issue the Approval as the node, and the
// host may not approve its own registration.
func TestAnswerRequestOnMemberHostSwitchOffReportsNoPower(t *testing.T) {
	n, key := runMemberHost(t, "")
	userID := secp256k1.Identity(secp256k1.PublicKey(key))
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	token, err := n.Modules().Find(apphostmod.ModuleName).(apphostmod.Module).ProvisionApp(ctx, nil)
	if err != nil {
		t.Fatalf("provision the manager: %v", err)
	}
	grantAnswer(t, ctx, n, token.Identity)
	id := fileRegistration(t, n, "app")

	for who, c := range map[string]struct {
		caller *astral.Identity
		want   error
	}{
		"the host":                  {n.Identity(), usermod.ErrNoPower},
		"the user":                  {userID, usermod.ErrNoPower},
		"an app granted the answer": {token.Identity, authapi.ErrNotPermitted},
	} {
		answer, err := n.User(c.caller).AnswerRequest(ctx, id, true, "node")
		if err == nil || err.Error() != c.want.Error() {
			t.Errorf("%v approves: %v, %v; want %q", who, answer, err, c.want)
		}
	}

	if got := approvalsBy(t, n, id, n.Identity(), 200*time.Millisecond); got != 0 {
		t.Fatalf("%v holds %d of its Approvals of %v; want none", n.Identity(), got, id)
	}
}

// grantAnswer has n sign and index a contract from n to app for the answer
// action of an app registration.
func grantAnswer(t *testing.T, ctx *astral.Context, n *nodetest.Node, app *astral.Identity) {
	t.Helper()
	sc := &authapi.SignedContract{Contract: &authapi.Contract{
		Issuer:    n.Identity(),
		Subject:   app,
		Clauses:   []*authapi.Clause{{Type: astral.String8(apphostapi.ApproveAppRegistrationAction{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}}
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	if err := authority.SignContract(ctx, sc); err != nil {
		t.Fatalf("sign the answer contract of %v: %v", app, err)
	}
	if err := authority.IndexContract(ctx, sc); err != nil {
		t.Fatalf("index the answer contract of %v: %v", app, err)
	}
}

// TestAutoAnswerWritesOneApprovalAcrossRestart: a node with
// register_self_approve on approves its own registration once, and after a
// restart its reactor writes no second Approval.
//
// why the second request: a pass reads the requests in insertion order and
// adds its entries in that order, so once the second request is approved, a
// pass after the restart has read the first one.
func TestAutoAnswerWritesOneApprovalAcrossRestart(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_self_approve: true\n"})
	n.Bootstrap("")
	first := fileRegistration(t, n, "first")
	awaitApproval(t, n, first, n.Identity())

	n.Restart()
	second := fileRegistration(t, n, "second")
	awaitApproval(t, n, second, n.Identity())

	if got := approvalsBy(t, n, first, n.Identity(), 200*time.Millisecond); got != 1 {
		t.Fatalf("%v holds %d of its Approvals of %v; want 1", n.Identity(), got, first)
	}
}

// TestPrivilegedNodeApprovesMemberHostRegistrationOnlyWhenAnswered: Member
// host b, its switch in the default state, off, files a registration.
// Privileged node a, with register_self_approve on, holds the request and
// approves nothing on its own, and b approves nothing either. Once a approves
// the request through user.answer_request, as the node or as the user whose
// key a holds, b mints the app on that Approval, and a receives its contract
// through sync.
//
// why a with the switch on: the switch lets a node approve only the
// registrations it files, never another host's.
func TestPrivilegedNodeApprovesMemberHostRegistrationOnlyWhenAnswered(t *testing.T) {
	for _, as := range []string{"node", "user"} {
		t.Run(as, func(t *testing.T) {
			a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "register_self_approve: true\n"})
			b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
			userID := a.Bootstrap("").Identity
			a.AddEndpoint(b)
			b.AddEndpoint(a)
			ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
			defer cancel()

			// why a goroutine: user.join waits until the user answers the join request.
			joined := make(chan error, 1)
			go func() {
				_, err := b.User(b.Identity()).Join(ctx, a.Identity().String(), "")
				joined <- err
			}()
			a.AnswerAsUser(userID, b.Identity(), true)
			if err := <-joined; err != nil {
				t.Fatalf("%v joins %v as a Member: %v", b.Identity(), a.Identity(), err)
			}

			id := fileRegistration(t, b, "app")
			nodetest.WaitFor(t, "a holds the request", func() bool {
				_, ok := userOf(a).SwarmGet(id)
				return ok
			})
			if got := approvalsBy(t, a, id, a.Identity(), 300*time.Millisecond); got != 0 {
				t.Fatalf("%v holds %d of its Approvals of %v with no answer; want none", a.Identity(), got, id)
			}
			if got := approvalsBy(t, b, id, b.Identity(), 0); got != 0 {
				t.Fatalf("%v holds %d of its Approvals of %v; want none", b.Identity(), got, id)
			}

			caller, issuer := a.Identity(), a.Identity()
			if as == "user" {
				caller, issuer = userID, userID
			}
			if _, err := a.User(caller).AnswerRequest(ctx, id, true, as); err != nil {
				t.Fatalf("approve %v as=%v on %v: %v", id, as, a.Identity(), err)
			}
			awaitApproval(t, b, id, issuer)

			// why: a sync still running when the test ends can reach the nodes of
			// the next test (see the fixme in core/nodetest); the app's contract is
			// the last entry the test adds, and a pulls it from b.
			appID, err := astral.ResolveObjectID(awaitResult(t, b, id))
			if err != nil {
				t.Fatalf("resolve the ID of the app's contract: %v", err)
			}
			nodetest.WaitFor(t, "a holds the app's contract", func() bool {
				_, ok := userOf(a).SwarmGet(appID)
				return ok
			})
		})
	}
}
