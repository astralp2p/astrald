package user_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// note: these tests restart the nodes of a join in one process (core/nodetest). A join keeps no
// state on the joiner, so every recovery is one more call of user.join: the carrier's set holds
// the request, the proposal and the joiner's signature, and the call finds them again.

// joinRig is the swarm of a join: a key node, which holds the user's key and answers; a carrier,
// a member that joined through the key node; and a joiner, which knows the carrier's endpoint
// and has not joined.
type joinRig struct {
	key, carrier, joiner *nodetest.Node
	userID               *astral.Identity
}

// newJoinRig runs the nodes of a join and waits until the carrier is a member of the swarm.
func newJoinRig(t *testing.T) *joinRig {
	t.Helper()

	r := &joinRig{key: nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})}
	r.userID = r.key.Bootstrap("").Identity
	waitActiveContract(t, r.key)

	r.carrier = nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	r.carrier.AddEndpoint(r.key)
	joinWhileUserAnswers(t, r.carrier, r.key, r.key)

	r.joiner = nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	r.joiner.AddEndpoint(r.carrier)
	return r
}

// pendingJoin is a user.join of the joiner at the trusted tier through the carrier that nobody
// has answered yet.
type pendingJoin struct {
	cancel func()
	done   chan error
}

// startJoin starts user.join on the joiner through the carrier, at the trusted tier.
func (r *joinRig) startJoin() *pendingJoin {
	ctx, cancel := netContext()
	p := &pendingJoin{cancel: cancel, done: make(chan error, 1)}
	go func() {
		_, err := r.joiner.User(r.joiner.Identity()).Join(ctx, r.carrier.Identity().String(), user.TierTrusted)
		p.done <- err
	}()
	return p
}

// drop ends the call as a client that gave up does, and waits until the node ended it.
func (p *pendingJoin) drop(t *testing.T) {
	t.Helper()

	p.cancel()
	select {
	case <-p.done:
	case <-time.After(nodetest.Timeout):
		t.Fatal("user.join did not end after its caller left")
	}
}

// waitPending waits until the key node and the carrier both hold the join request of the joiner
// and the joiner's signature on its proposal, and returns the ID of the request.
func (r *joinRig) waitPending(t *testing.T) *astral.ObjectID {
	t.Helper()

	var id *astral.ObjectID
	for _, n := range []*nodetest.Node{r.carrier, r.key} {
		store := swarmStoreOf(t, n)
		nodetest.WaitFor(t, "the join request and the joiner's signature in the set of "+n.Identity().String(), func() bool {
			ids := joinRequestsOf(store, r.joiner.Identity())
			if len(ids) != 1 || signaturesOf(store, r.joiner.Identity()) != 1 {
				return false
			}
			id = ids[0]
			return true
		})
	}
	return id
}

// requireOneJoin fails unless each node of the rig holds one join request of the joiner, the
// request id, its one proposal signature of the joiner and one membership of the joiner, the
// membership m that answers the request.
func (r *joinRig) requireOneJoin(t *testing.T, id *astral.ObjectID, m *auth.SignedContract) {
	t.Helper()

	if m.RequestID == nil || !m.RequestID.IsEqual(id) {
		t.Errorf("the membership answers the request %v; want %v", m.RequestID, id)
	}
	if active := activeContractOf(r.joiner); active == nil || !resolveID(t, active).IsEqual(resolveID(t, m)) {
		t.Errorf("the active contract of the joiner is %v; want the membership the join returned", active)
	}
	for _, n := range []*nodetest.Node{r.joiner, r.carrier, r.key} {
		store := swarmStoreOf(t, n)
		nodetest.WaitFor(t, "the membership of the joiner in the set of "+n.Identity().String(), func() bool {
			return store.Has(resolveID(t, m))
		})
		// why not the joiner: it pulls the request after its claim.
		if got := joinRequestsOf(store, r.joiner.Identity()); len(got) != 1 && n != r.joiner {
			t.Errorf("the set of %v holds %d join requests of the joiner; want one", n.Identity(), len(got))
		}
		if got := membershipsOf(store, r.joiner.Identity()); got != 1 {
			t.Errorf("the set of %v holds %d memberships of the joiner; want one", n.Identity(), got)
		}
	}
	if got := signaturesOf(swarmStoreOf(t, r.carrier), r.joiner.Identity()); got != 1 {
		t.Errorf("the carrier holds %d signatures of the joiner; want one", got)
	}
}

// requireNoMembership fails unless no node of the rig holds a membership of the joiner and the
// joiner is unclaimed.
func (r *joinRig) requireNoMembership(t *testing.T) {
	t.Helper()

	for _, n := range []*nodetest.Node{r.joiner, r.carrier, r.key} {
		if got := membershipsOf(swarmStoreOf(t, n), r.joiner.Identity()); got != 0 {
			t.Errorf("the set of %v holds %d memberships of the joiner; want none", n.Identity(), got)
		}
	}
	if active := activeContractOf(r.joiner); active != nil {
		t.Errorf("the joiner is claimed by %v; want it unclaimed", active)
	}
}

// TestJoinAfterCarrierRestart: a joiner that gave up leaves its request open on the carrier and
// the key node. The carrier restarts, the joiner calls user.join again, and the user answers
// while it waits. The call reattaches to the first request, so each set holds one request, one
// signature of the joiner and one membership.
func TestJoinAfterCarrierRestart(t *testing.T) {
	r := newJoinRig(t)
	first := r.startJoin()
	id := r.waitPending(t)
	first.drop(t)

	r.carrier.Restart()
	// why the endpoint: a restarted node listens on a new port, and the joiner dials the one it
	// knows.
	r.joiner.AddEndpoint(r.carrier)

	m := joinWhileUserAnswers(t, r.joiner, r.carrier, r.key)
	r.requireOneJoin(t, id, m)
}

// TestJoinAfterJoinerRestart: a joiner that restarted calls user.join again, and the user
// answers while it waits. The carrier still holds the joiner's signature, so the call asks for
// none and the one request ends in one membership.
func TestJoinAfterJoinerRestart(t *testing.T) {
	r := newJoinRig(t)
	first := r.startJoin()
	id := r.waitPending(t)
	first.drop(t)

	r.joiner.Restart()

	m := joinWhileUserAnswers(t, r.joiner, r.carrier, r.key)
	r.requireOneJoin(t, id, m)
}

// TestOfflineJoinerCollectsMembershipFromAnyMember: the user answers while the joiner is down,
// and the joiner, once back, calls user.join through another member than the carrier. That
// member hands over the membership at once and files nothing.
func TestOfflineJoinerCollectsMembershipFromAnyMember(t *testing.T) {
	r := newJoinRig(t)
	other := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	other.AddEndpoint(r.key)
	joinWhileUserAnswers(t, other, r.key, r.key)

	first := r.startJoin()
	id := r.waitPending(t)
	first.drop(t)

	r.joiner.Stop()
	r.key.AnswerAsUser(r.userID, r.joiner.Identity(), user.TierTrusted, true)
	otherStore := swarmStoreOf(t, other)
	nodetest.WaitFor(t, "another member holds the membership of the joiner", func() bool {
		return membershipsOf(otherStore, r.joiner.Identity()) == 1
	})

	r.joiner.Restart()
	r.joiner.AddEndpoint(other)
	if active := activeContractOf(r.joiner); active != nil {
		t.Fatalf("the joiner holds %v after its restart; want it unclaimed until it calls user.join", active)
	}
	ctx, cancel := netContext()
	defer cancel()
	m, err := r.joiner.User(r.joiner.Identity()).Join(ctx, other.Identity().String(), user.TierTrusted)
	if err != nil {
		t.Fatalf("user.join through %v: %v", other.Identity(), err)
	}
	r.requireOneJoin(t, id, m)
}

// TestDeclinedOrExpiredJoinLeavesNothing: a join the user declined and a join that expired leave
// no membership. A Decline ends no wait, so a later approval still answers the same request; an
// expired request is dead, and the next user.join files a new one.
func TestDeclinedOrExpiredJoinLeavesNothing(t *testing.T) {
	t.Run("declined", func(t *testing.T) {
		r := newJoinRig(t)
		pending := r.startJoin()
		id := r.waitPending(t)

		if d, ok := r.key.AnswerAsUser(r.userID, r.joiner.Identity(), user.TierTrusted, false).(*user.SignedDecline); !ok || d.IsNil() {
			t.Fatalf("the user declined and got %v; want a decline", d)
		}
		select {
		case err := <-pending.done:
			t.Fatalf("user.join ended after the decline with %v; want it to wait on", err)
		case <-time.After(time.Second):
		}
		pending.drop(t)
		r.requireNoMembership(t)

		m := joinWhileUserAnswers(t, r.joiner, r.carrier, r.key)
		r.requireOneJoin(t, id, m)
	})

	t.Run("expired", func(t *testing.T) {
		r := newJoinRig(t)
		// why: a request lasts an hour, so the test files one that is nearly over.
		expiring := fileJoinRequestExpiringIn(t, r.carrier, r.joiner.Identity(), 8*time.Second)

		pending := r.startJoin()
		defer pending.cancel()
		err := <-pending.done
		if err == nil || !strings.Contains(err.Error(), usermod.ErrRequestExpired.Error()) {
			t.Fatalf("user.join = %v; want %v", err, usermod.ErrRequestExpired)
		}
		r.requireNoMembership(t)

		m := joinWhileUserAnswers(t, r.joiner, r.carrier, r.key)
		if m.RequestID.IsEqual(expiring) {
			t.Fatalf("the new join answers the request %v that expired", expiring)
		}
		for _, n := range []*nodetest.Node{r.carrier, r.key} {
			if got := joinRequestsOf(swarmStoreOf(t, n), r.joiner.Identity()); len(got) != 2 {
				t.Errorf("the set of %v holds %d join requests of the joiner; want the expired one and a new one", n.Identity(), len(got))
			}
		}
	})
}

// fileJoinRequestExpiringIn adds to the set of carrier a join request of joiner at the trusted
// tier that expires in left, signed by the carrier as user.carry_join signs it, and returns its
// ID.
func fileJoinRequestExpiringIn(t *testing.T, carrier *nodetest.Node, joiner *astral.Identity, left time.Duration) *astral.ObjectID {
	t.Helper()

	ctx, cancel := netContext()
	defer cancel()
	filed := astral.Time(time.Now().Add(left - user.RequestTimeout))
	body := &user.JoinRequest{
		Joiner:  joiner,
		Carrier: carrier.Identity(),
		Tier:    user.TierTrusted,
		FiledAt: filed,
		Timeout: user.RequestDeadline(filed),
	}
	signed := &user.SignedJoinRequest{JoinRequest: body, CarrierSig: signAsNode(t, ctx, carrier, body)}
	id, err := usersOf(carrier).SwarmAdd(ctx, signed)
	if err != nil {
		t.Fatalf("add the join request: %v", err)
	}
	return id
}

// joinRequestsOf returns the IDs of the join requests of joiner in store, whatever their status.
func joinRequestsOf(store *swarmstate.Store, joiner *astral.Identity) (ids []*astral.ObjectID) {
	swarmstate.EachRequest(store, time.Now(), func(id *astral.ObjectID, _ user.RequestStatus, obj astral.Object) bool {
		if r, ok := obj.(*user.SignedJoinRequest); ok && !r.IsNil() && r.Joiner.IsEqual(joiner) {
			ids = append(ids, id)
		}
		return true
	})
	return ids
}

// signaturesOf returns how many signatures of signer on a proposal store holds.
func signaturesOf(store *swarmstate.Store, signer *astral.Identity) (n int) {
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		if s, ok := obj.(*user.ContractSignature); ok && s.Signer.IsEqual(signer) {
			n++
		}
		return true
	})
	return n
}

// TestRestoredFromWordsNodeJoinsAndAnswersItsOwnRequest: the node that generated the user's words
// is gone, and a node claimed from the same words holds the user's key and a membership no peer
// holds. It calls user.carry_join on a member as the joiner, signs the proposal of its membership,
// and answers its own request as the user. The member pulls that answer, assembles the
// membership and hands it over on the next call.
//
// note: the test plays the joiner's side of user.carry_join: user.join refuses a claimed node, and
// its session does not keep the carrier's membership in the joiner's set.
// why the restart: the member asked the restored node for its set when their link formed, before
// the restored node held the member's membership, and was refused. It asks again only when a link
// forms, and the restart forms one.
// fixme: a restored node completes its join only through a new link; the carrier does not pull
// the set of a joiner again once the joiner signed.
func TestRestoredFromWordsNodeJoinsAndAnswersItsOwnRequest(t *testing.T) {
	first := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := first.Bootstrap("")
	waitActiveContract(t, first)
	member := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	member.AddEndpoint(first)
	joinWhileUserAnswers(t, member, first, first)
	first.Stop()

	restored := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	restored.Bootstrap(string(claim.Mnemonic))
	waitActiveContract(t, restored)
	restored.AddEndpoint(member)
	memberStore := swarmStoreOf(t, member)
	if got := membershipsOf(memberStore, restored.Identity()); got != 0 {
		t.Fatalf("the member holds %d memberships of the restored node before it joins; want none", got)
	}

	ctx, cancel := netContext()
	defer cancel()
	call := make(chan error, 1)
	go func() {
		_, err := carryJoinOn(ctx, restored, member, joinerStores(t, ctx, restored))
		call <- err
	}()
	answer, ok := restored.AnswerAsUser(claim.Identity, restored.Identity(), user.TierTrusted, true).(*user.ContractSignature)
	if !ok || !answer.Signer.IsEqual(claim.Identity) {
		t.Fatalf("the restored node answered %v; want the signature of the user", answer)
	}
	cancel()
	<-call

	ids := joinRequestsOf(memberStore, restored.Identity())
	if len(ids) != 1 {
		t.Fatalf("the member holds %d join requests of the restored node; want one", len(ids))
	}
	restored.Restart()
	nodetest.WaitFor(t, "the member holds the membership that answers the request", func() bool {
		return membershipFor(memberStore, restored.Identity(), ids[0]) != nil
	})

	ctx, cancel = netContext()
	defer cancel()
	objs, err := carryJoinOn(ctx, restored, member, joinerStores(t, ctx, restored))
	if err != nil || len(objs) != 2 {
		t.Fatalf("carry_join = %v, got %v; want the membership of the member and the restored node's", err, objs)
	}
	m, ok := objs[1].(*auth.SignedContract)
	if !ok || !m.Issuer.IsEqual(claim.Identity) || !m.Subject.IsEqual(restored.Identity()) || !user.TierOnly(m.Contract, user.TierTrusted) {
		t.Fatalf("handed over %v; want a trusted membership of the restored node issued by the user", objs[1])
	}
	if m.RequestID == nil || !m.RequestID.IsEqual(ids[0]) || !bytes.Equal(m.IssuerSig.Data, answer.Sig.Data) {
		t.Errorf("the membership answers %v with another signature than the user's; want the request %v and the user's answer", m.RequestID, ids[0])
	}
	if got := joinRequestsOf(swarmStoreOf(t, restored), restored.Identity()); len(got) != 1 {
		t.Errorf("the restored node holds %d join requests of its own; want one", len(got))
	}
}

// joinerStores returns the reply of a joiner that is claimed already, which holds the set of its
// own: it adds each membership, request and proposal the carrier sends to the set of joiner, and
// signs a proposal with its node key and adds that signature too.
func joinerStores(t *testing.T, ctx *astral.Context, joiner *nodetest.Node) func(astral.Object) (astral.Object, error) {
	return func(obj astral.Object) (astral.Object, error) {
		switch o := obj.(type) {
		case *auth.SignedContract, *user.SignedJoinRequest:
			_, err := usersOf(joiner).SwarmAdd(ctx, o)
			return nil, err
		case *user.SignedContractProposal:
			if _, err := usersOf(joiner).SwarmAdd(ctx, o); err != nil {
				return nil, err
			}
			sig := signAsNode(t, ctx, joiner, o.Contract)
			_, err := usersOf(joiner).SwarmAdd(ctx, &user.ContractSignature{ProposalID: resolveID(t, o), Signer: joiner.Identity(), Sig: sig})
			return sig, err
		}
		return nil, nil
	}
}

// membershipFor returns the membership of subject in store that answers the request, or nil.
func membershipFor(store *swarmstate.Store, subject *astral.Identity, request *astral.ObjectID) (found *auth.SignedContract) {
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		if ok && !sc.IsNil() && sc.Subject.IsEqual(subject) && sc.RequestID != nil && sc.RequestID.IsEqual(request) {
			found = sc
		}
		return found == nil
	})
	return found
}
