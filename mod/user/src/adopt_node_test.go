package user_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/crypto"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// note: these tests run the adopting member and the adopted node in one
// process (core/nodetest). The member dials the node at the tcp endpoint
// AddEndpoint gives it, and the node's user.join calls user.carry_join back
// over that link.

// requireMembership fails unless m is a Membership of subject issued by
// issuer.
func requireMembership(t *testing.T, m *authapi.SignedContract, issuer, subject *astral.Identity) {
	t.Helper()
	if m.IsNil() || !m.Issuer.IsEqual(issuer) || !m.Subject.IsEqual(subject) || !user.IsMembership(m.Contract) {
		t.Fatalf("got %v; want a Membership of %v issued by %v", m, subject, issuer)
	}
}

// TestUserAdoptsUnclaimedNodeInOneCall: the user calls user.adopt for a fresh
// node on the member that holds the user key. The call alone claims the
// node: the member's set holds the join request it carries for the node, the
// proposal, the node's signature on it, the user's signature on it, which is
// the user's approval, and the membership the call returns; the node follows
// the member, and both read that it holds the power asked for and no other.
func TestUserAdoptsUnclaimedNodeInOneCall(t *testing.T) {
	a := runClaimed(t, "")
	userID := activeContractOf(a).Issuer
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	a.AddEndpoint(b)

	ctx, cancel := netContext()
	defer cancel()
	m, err := userOn(a, a, userID).Adopt(ctx, b.Identity().String(), "manage_user_data")
	if err != nil {
		t.Fatalf("user.adopt of %v on %v: %v", b.Identity(), a.Identity(), err)
	}
	// note: a holds every power, so it issues the membership of a node that asks for no more than
	// manage_user_data, and signs it with its own key.
	requireMembership(t, m, a.Identity(), b.Identity())
	if active := activeContractOf(b); !resolveID(t, active).IsEqual(resolveID(t, m)) {
		t.Fatalf("the node's active contract is %v; want the membership user.adopt returned", active)
	}

	store := swarmStoreOf(t, a)
	r, ok := func() (*user.SignedJoinRequest, bool) {
		obj, _ := store.Get(m.RequestID)
		r, ok := obj.(*user.SignedJoinRequest)
		return r, ok
	}()
	if !ok || !r.Carrier.IsEqual(a.Identity()) || !r.Joiner.IsEqual(b.Identity()) {
		t.Fatalf("the membership answers %v; want a join request of %v that %v carries", m.RequestID, b.Identity(), a.Identity())
	}
	p := proposalIn(store, a.Identity(), m.RequestID)
	if p == nil || signatureIn(store, resolveID(t, p), b.Identity()) == nil || signatureIn(store, resolveID(t, p), a.Identity()) == nil {
		t.Fatal("the member does not hold the proposal and the signatures of the node and the member on it")
	}
	if !store.Has(resolveID(t, m)) {
		t.Fatal("the member does not hold the membership")
	}

	bStore := swarmStoreOf(t, b)
	nodetest.WaitFor(t, "the node pulls the membership of the member", func() bool {
		return bStore.Has(resolveID(t, activeContractOf(a)))
	})
	waitPowers(t, b.Identity(), []string{"manage_user_data"}, a, b)
	for _, n := range []*nodetest.Node{a, b} {
		if walkAllows(n, b.Identity(), managerRole) {
			t.Errorf("%v reads that the node holds %v; want the power asked for alone", n.Identity(), managerRole)
		}
	}
	settleJoins(t, a, b)
}

// TestAdoptThroughMemberWithoutKeyWaitsForTheUser: the user calls user.adopt
// on a member that does not hold the user key. The node signs the proposal,
// and the request stays open, with no answer of the user, until the user
// approves it on the node that holds the key; user.adopt then returns the
// membership that answer signed.
func TestAdoptThroughMemberWithoutKeyWaitsForTheUser(t *testing.T) {
	a := runClaimed(t, "")
	c := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	c.AddEndpoint(a)
	joinWhileUserAnswers(t, c, a, a)
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	c.AddEndpoint(b)

	requireAdoptWaitsForTheUser(t, c, a, activeContractOf(a).Issuer, b.Identity())
	settleJoins(t, a, c, b)
}

// TestAdoptByAnotherCallerWaitsForTheUser: a caller other than the user and
// the node, whom the member that holds the user key grants the adopt_node
// action, calls user.adopt on that member. The member does not sign as the user: the
// request stays open, with no answer of the user, until the user approves it
// with user.answer_request.
//
// why: only the user's own call is the approval; an approval for every
// caller that passes adopt_node would give a delegate the user's signature
// on a membership of its choosing.
func TestAdoptByAnotherCallerWaitsForTheUser(t *testing.T) {
	a := runClaimed(t, "")
	delegate := astral.GenerateIdentity()
	authOf(a).Add(authmod.Func[*user.AdoptNodeAction](func(_ *astral.Context, action *user.AdoptNodeAction) bool {
		return action.Actor().IsEqual(delegate)
	}))
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	a.AddEndpoint(b)

	requireAdoptWaitsForTheUser(t, a, a, delegate, b.Identity())
	settleJoins(t, a, b)
}

// TestNodeAdoptsWithItsOwnKey: the node's own identity calls user.adopt on a
// member that holds the manage_swarm power, for manage_user_data. The member
// approves the join as itself, and the call returns the membership it issued.
func TestNodeAdoptsWithItsOwnKey(t *testing.T) {
	a := runClaimed(t, "")
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	a.AddEndpoint(b)

	ctx, cancel := netContext()
	defer cancel()
	m, err := userOn(a, a, a.Identity()).Adopt(ctx, b.Identity().String(), "manage_user_data")
	if err != nil {
		t.Fatalf("user.adopt of %v on %v as the node: %v", b.Identity(), a.Identity(), err)
	}
	requireMembership(t, m, a.Identity(), b.Identity())
	settleJoins(t, a, b)
}

// TestNodeAdoptForAUserPowerIsRefused: the node's own identity, a manager,
// calls user.adopt for manage_swarm, which only the user grants, on itself.
// The call is refused and files no join request.
func TestNodeAdoptForAUserPowerIsRefused(t *testing.T) {
	a := runClaimed(t, "")
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	a.AddEndpoint(b)

	ctx, cancel := netContext()
	defer cancel()
	if _, err := userOn(a, a, a.Identity()).Adopt(ctx, b.Identity().String(), "manage_swarm"); !errors.Is(err, authapi.ErrNotPermitted) {
		t.Fatalf("user.adopt for manage_swarm as the node: %v; want %v", err, authapi.ErrNotPermitted)
	}
	if ids := joinRequestsOf(swarmStoreOf(t, a), b.Identity()); len(ids) != 0 {
		t.Fatalf("the refused adoption filed the join requests %v", ids)
	}
}

// requireAdoptWaitsForTheUser calls user.adopt of target for powers on
// carrier as caller. It fails unless target signs the proposal of its
// membership on carrier, the request then stays open with no answer of the
// user until the user approves it on keyNode, and user.adopt returns the
// membership that answer signed.
func requireAdoptWaitsForTheUser(t *testing.T, carrier, keyNode *nodetest.Node, caller, target *astral.Identity, powers ...string) {
	t.Helper()
	userID := activeContractOf(keyNode).Issuer

	ctx, cancel := netContext()
	defer cancel()
	type adopted struct {
		m   *authapi.SignedContract
		err error
	}
	result := make(chan adopted, 1)
	go func() {
		m, err := userOn(carrier, carrier, caller).Adopt(ctx, target.String(), strings.Join(powers, ","))
		result <- adopted{m, err}
	}()

	store := swarmStoreOf(t, carrier)
	var proposal *astral.ObjectID
	nodetest.WaitFor(t, "the node signs the proposal of its membership on the member", func() bool {
		ids := joinRequestsOf(store, target)
		if len(ids) != 1 {
			return false
		}
		if p := proposalIn(store, carrier.Identity(), ids[0]); p != nil {
			proposal = resolveID(t, p)
		}
		return proposal != nil && signatureIn(store, proposal, target) != nil
	})
	select {
	case r := <-result:
		t.Fatalf("user.adopt returned %v, %v before the user answered", r.m, r.err)
	case <-time.After(500 * time.Millisecond):
	}
	if signatureIn(store, proposal, userID) != nil {
		t.Fatal("the member signed as the user before the user answered")
	}

	answer, ok := keyNode.AnswerAsUser(userID, target, true).(*user.ContractSignature)
	if !ok {
		t.Fatalf("the user answered %v; want a signature", answer)
	}
	r := <-result
	if r.err != nil {
		t.Fatalf("user.adopt of %v on %v: %v", target, carrier.Identity(), r.err)
	}
	requireMembership(t, r.m, answer.Signer, target)
	if !bytes.Equal(r.m.IssuerSig.Data, answer.Sig.Data) {
		t.Fatal("the membership does not carry the signature the user answered with")
	}
}

// TestAdoptOfExpelledNodeIsRefused: a node that holds its own expulsion by
// the user refuses the invitation of a member that lacks the ban, once the
// member shows its membership. The node signs nothing and stays unclaimed,
// so no membership of it can be assembled.
//
// note: the node was claimed from the user's words and expelled while the
// member never saw it, so the member holds neither its membership nor its
// ban; a member that holds the ban refuses the adoption itself
// (TestAdoptRefusesTargetThatIsAlreadyAMember).
// note: the member files its request and proposal before it shows its
// membership, as user.carry_join does for every joiner.
func TestAdoptOfExpelledNodeIsRefused(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	waitActiveContract(t, a)
	b := runClaimed(t, string(claim.Mnemonic))

	ctx, cancel := netContext()
	defer cancel()
	e := &user.Expulsion{Issuer: claim.Identity, Subject: b.Identity(), ExpelledAt: astral.Now()}
	sig, err := b.Modules().Find("crypto").(crypto.Module).Sign(ctx, secp256k1.FromIdentity(claim.Identity), e)
	if err != nil {
		t.Fatalf("sign the expulsion as the user: %v", err)
	}
	if _, err := usersOf(b).SwarmAdd(ctx, &user.SignedExpulsion{Expulsion: e, IssuerSig: sig}); err != nil {
		t.Fatalf("add the expulsion: %v", err)
	}
	nodetest.WaitFor(t, "the node leaves the swarm", func() bool { return activeContractOf(b) == nil })
	a.AddEndpoint(b)

	_, err = userOn(a, a, claim.Identity).Adopt(ctx, b.Identity().String(), "")
	if err == nil || !strings.Contains(err.Error(), user.ErrExpelled.Error()) {
		t.Fatalf("user.adopt = %v; want %v", err, user.ErrExpelled)
	}
	if active := activeContractOf(b); active != nil {
		t.Fatalf("the node is claimed with %v; want unclaimed", active)
	}
	store := swarmStoreOf(t, a)
	if n, m := signaturesOf(store, b.Identity()), membershipsOf(store, b.Identity()); n != 0 || m != 0 {
		t.Fatalf("the member holds %d signatures and %d memberships of the node; want none", n, m)
	}
}

// TestAdoptOfClaimedNodeIsRefused: a node claimed by another user answers the
// invitation user.ErrAlreadyClaimed, and the member files nothing for it.
func TestAdoptOfClaimedNodeIsRefused(t *testing.T) {
	a := runClaimed(t, "")
	userID := activeContractOf(a).Issuer
	b := runClaimed(t, "")
	before := activeContractOf(b)
	a.AddEndpoint(b)

	ctx, cancel := netContext()
	defer cancel()
	_, err := userOn(a, a, userID).Adopt(ctx, b.Identity().String(), "")
	if err == nil || !strings.Contains(err.Error(), user.ErrAlreadyClaimed.Error()) {
		t.Fatalf("user.adopt = %v; want %v", err, user.ErrAlreadyClaimed)
	}
	if after := activeContractOf(b); !resolveID(t, after).IsEqual(resolveID(t, before)) {
		t.Fatalf("the node's active contract is %v; want %v", after, before)
	}
	if ids := joinRequestsOf(swarmStoreOf(t, a), b.Identity()); len(ids) != 0 {
		t.Fatalf("the member filed %v; want nothing", ids)
	}
}

// TestAdoptEndsWhenTheCallerDisconnects: the user calls user.adopt on a
// member without the user key and leaves while the request waits for the
// user. The user.join the member opened on the node ends within a bound, the
// request stays open, and nobody signs it as the user.
//
// why the session: the adoption keeps no state, so only the join it carries
// shows that it stopped with the caller.
func TestAdoptEndsWhenTheCallerDisconnects(t *testing.T) {
	a := runClaimed(t, "")
	userID := activeContractOf(a).Issuer
	c := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	c.AddEndpoint(a)
	joinWhileUserAnswers(t, c, a, a)
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	c.AddEndpoint(b)

	ctx, cancel := netContext()
	defer cancel()
	callCtx, leave := ctx.WithCancel()
	defer leave()
	result := make(chan error, 1)
	go func() {
		_, err := userOn(c, c, userID).Adopt(callCtx, b.Identity().String(), "")
		result <- err
	}()

	store := swarmStoreOf(t, c)
	var request, proposal *astral.ObjectID
	nodetest.WaitFor(t, "the node signs the proposal of its membership on the member", func() bool {
		ids := joinRequestsOf(store, b.Identity())
		if len(ids) != 1 {
			return false
		}
		request = ids[0]
		if p := proposalIn(store, c.Identity(), request); p != nil {
			proposal = resolveID(t, p)
		}
		return proposal != nil && signatureIn(store, proposal, b.Identity()) != nil
	})
	if n := joinSessionsTo(t, c, b.Identity()); n != 1 {
		t.Fatalf("the member holds %d user.join sessions to the node while the request waits; want 1", n)
	}

	leave()
	select {
	case <-result:
	case <-time.After(nodetest.Timeout):
		t.Fatal("user.adopt did not return after the caller left")
	}
	nodetest.WaitFor(t, "the user.join of the member on the node ends", func() bool {
		return joinSessionsTo(t, c, b.Identity()) == 0
	})
	if status := requestStatus(store, request); status != user.RequestOpen {
		t.Fatalf("the request is %v after the caller left; want %v", status, user.RequestOpen)
	}
	if signatureIn(store, proposal, userID) != nil {
		t.Fatal("the member signed the request as the user after the caller left")
	}
	settleJoins(t, a, c)
}

// TestAdoptOfUnreachableNodeAnswersRouteNotFound: user.adopt of a node the
// member knows no endpoint for answers route not found once the route wait
// passes, and the member files no join request for it.
func TestAdoptOfUnreachableNodeAnswersRouteNotFound(t *testing.T) {
	a := runClaimed(t, "")
	userID := activeContractOf(a).Issuer
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})

	ctx, cancel := netContext()
	defer cancel()
	start := time.Now()
	_, err := userOn(a, a, userID).Adopt(ctx, b.Identity().String(), "")
	if err == nil || !strings.Contains(err.Error(), "route not found") {
		t.Fatalf("user.adopt of an unreachable node answered %v; want route not found", err)
	}
	if took := time.Since(start); took < usersrc.JoinWaitForTest {
		t.Fatalf("the refusal came after %v; want after the %v route wait", took, usersrc.JoinWaitForTest)
	}
	if ids := joinRequestsOf(swarmStoreOf(t, a), b.Identity()); len(ids) != 0 {
		t.Fatalf("the member filed %v; want nothing", ids)
	}
}

// joinSessionsTo returns how many open user.join sessions n holds to target
// (nodes.sessions, as n).
func joinSessionsTo(t *testing.T, n *nodetest.Node, target *astral.Identity) (count int) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	ch, err := clientOn(n, n, n.Identity()).QueryChannel(ctx, nodes.MethodSessions, nil)
	if err != nil {
		t.Fatalf("nodes.sessions on %v: %v", n.Identity(), err)
	}
	defer ch.Close()
	err = ch.Switch(func(s *nodes.SessionInfo) error {
		if bool(s.Outbound) && s.RemoteIdentity.IsEqual(target) && strings.HasPrefix(string(s.Query), user.OpJoin+"?") {
			count++
		}
		return nil
	}, channel.BreakOnEOS, channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx))
	if err != nil {
		t.Fatalf("nodes.sessions on %v: %v", n.Identity(), err)
	}
	return count
}

// requestStatus returns the status of the request id in store, or the empty
// status when store holds no such request.
func requestStatus(store *swarmstate.Store, id *astral.ObjectID) (found user.RequestStatus) {
	store.EachRequest(time.Now(), func(rid *astral.ObjectID, status user.RequestStatus, _ astral.Object) bool {
		if rid.IsEqual(id) {
			found = status
			return false
		}
		return true
	})
	return found
}
