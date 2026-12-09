package apphost_test

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	dirmod "github.com/astralp2p/astrald/mod/dir"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// acceptInvites is the user config of a node that accepts every membership
// offered to it.
const acceptInvites = "policies:\n  swarm_invite: accept_all\n"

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
	body := &user.ApphostRegisterIdentityRequest{
		FiledBy: n.Identity(), Name: astral.String8(name), FiledAt: now, Timeout: user.RequestDeadline(now),
	}
	sig, err := n.Modules().Find("crypto").(cryptomod.Module).Sign(ctx, secp256k1.FromIdentity(n.Identity()), body)
	if err != nil {
		t.Fatalf("sign the request as %v: %v", n.Identity(), err)
	}
	req := &user.SignedApphostRegisterIdentityRequest{ApphostRegisterIdentityRequest: body, FiledBySig: sig}

	var id *astral.ObjectID
	nodetest.WaitFor(t, "the set admits the registration", func() bool {
		id, err = userOf(n).SwarmAdd(ctx, req)
		return err == nil
	})
	return id
}

// approvalsBy returns the number of Approvals of the request req by issuer
// that n holds once watch has passed.
func approvalsBy(t *testing.T, n *nodetest.Node, req *astral.ObjectID, issuer *astral.Identity, watch time.Duration) (count int) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(watch)
	defer cancel()

	_, err := userOf(n).SwarmAwait(ctx, req, func(answer astral.Object) {
		if a, ok := answer.(*user.SignedApproval); ok && a.Issuer.IsEqual(issuer) {
			count++
		}
	})
	if ctx.Err() == nil {
		t.Fatalf("await %v on %v: %v; want the wait to run out", req, n.Identity(), err)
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
		if a, ok := answer.(*user.SignedApproval); ok && a.Issuer.IsEqual(issuer) {
			found = true
			cancel()
		}
	})
	if !found {
		t.Fatalf("%v holds no Approval of %v by %v: %v", n.Identity(), req, issuer, err)
	}
}

// runMemberHost runs a node that a user whose key the test holds has claimed
// as a Member, with apphost config apphost, and returns it with the user.
func runMemberHost(t *testing.T, apphost string) (*nodetest.Node, *astral.Identity) {
	t.Helper()
	n := nodetest.Run(t, nodetest.Config{"user": acceptInvites, "apphost": apphost})
	key := secp256k1.New()
	userID := secp256k1.Identity(secp256k1.PublicKey(key))

	c, err := user.NewMembership(userID, n.Identity(), user.TierMember, nil, usermod.DefaultContractValidity)
	if err != nil {
		t.Fatalf("new membership: %v", err)
	}
	sig, err := secp256k1sig.SignASN1(key, c.SignableHash())
	if err != nil {
		t.Fatalf("sign as the user: %v", err)
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	if _, err := n.User(n.Identity()).AcceptMembership(ctx, c, sig); err != nil {
		t.Fatalf("claim %v as a Member: %v", n.Identity(), err)
	}
	return n, userID
}

// TestAnswerRequestOnMemberHostSwitchOffReportsNoPower: on a Member host with
// register_self_approve in its default state, off, user.answer_request
// refuses to approve the host's own registration with "no power", for the
// host, for a manager app the host granted the answer action and for the
// user, and the host holds no Approval of it.
//
// why the manager's grant: power comes only from the handlers, and the
// host's clause is node-local, so a contract the host signs hands on nothing.
// why the user too: the host would issue the user's Approval, and the host
// may not approve its own registration.
func TestAnswerRequestOnMemberHostSwitchOffReportsNoPower(t *testing.T) {
	n, userID := runMemberHost(t, "")
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	grant := []*auth.Permit{{Action: astral.String8(user.ApproveAppRegistrationAction{}.ObjectType())}}
	token, err := n.Modules().Find(apphostmod.ModuleName).(apphostmod.Module).ProvisionApp(ctx, grant, nil)
	if err != nil {
		t.Fatalf("provision the manager: %v", err)
	}
	id := fileRegistration(t, n, "app")

	callers := map[string]*astral.Identity{"the host": n.Identity(), "the manager": token.Identity, "the user": userID}
	for who, caller := range callers {
		answer, err := n.User(caller).AnswerRequest(ctx, id, true)
		if err == nil || err.Error() != usermod.ErrNoPower.Error() {
			t.Errorf("%v approves: %v, %v; want %q", who, answer, err, usermod.ErrNoPower)
		}
	}

	if got := approvalsBy(t, n, id, n.Identity(), 200*time.Millisecond); got != 0 {
		t.Fatalf("%v holds %d of its Approvals of %v; want none", n.Identity(), got, id)
	}
}

// TestAutoAnswerWritesOneApprovalAcrossRestart: a Privileged node approves
// its own registration once, and after a restart its reactor writes no second
// Approval.
//
// why the second request: a pass reads the requests in insertion order and
// adds its entries in that order, so once the second request is approved, a
// pass after the restart has read the first one.
func TestAutoAnswerWritesOneApprovalAcrossRestart(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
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

// TestPrivilegedNodeAnswersMemberHostRegistration: Member host b files a
// registration, and its switch is off. The reactor of Privileged node a
// approves it once the request reaches a, and b receives the Approval
// through sync.
func TestPrivilegedNodeAnswersMemberHostRegistration(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	b := nodetest.Run(t, nodetest.Config{"user": acceptInvites, "apphost": ""})
	userID := a.Bootstrap("").Identity
	a.AddEndpoint(b)
	b.AddEndpoint(a)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	if _, err := a.User(userID).Adopt(ctx, b.Identity().String()); err != nil {
		t.Fatalf("adopt %v as a Member: %v", b.Identity(), err)
	}

	id := fileRegistration(t, b, "app")
	awaitApproval(t, b, id, a.Identity())

	// why: a sync still running when the test ends can reach the nodes of
	// the next test (see the fixme in core/nodetest); the alias pull is the
	// last step of a sync a test can see.
	nodetest.WaitFor(t, "a and b link and each holds the alias of the other", func() bool {
		return a.IsLinked(b.Identity()) && b.IsLinked(a.Identity()) && holdsAlias(a, b.Identity()) && holdsAlias(b, a.Identity())
	})
}

// holdsAlias reports whether n holds an alias for id.
func holdsAlias(n *nodetest.Node, id *astral.Identity) bool {
	alias, err := n.Modules().Find("dir").(dirmod.Module).GetAlias(id)
	return err == nil && alias != ""
}
