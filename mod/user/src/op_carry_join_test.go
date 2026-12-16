package user

import (
	"errors"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// carryFixture is a claimed carrier whose SwarmState holds its own
// membership, whose crypto signs with the marker signature, and which is
// linked to joiner alone. It records every push.
type carryFixture struct {
	*storeFixture
	joiner *astral.Identity
}

func newCarryFixture(t *testing.T) *carryFixture {
	t.Helper()
	f := &carryFixture{storeFixture: newStoreFixture(t, true), joiner: astral.GenerateIdentity()}
	f.mod.Crypto = signingCrypto{}
	// why: the joiner is linked, so an expulsion of the joiner added to the
	// set is pushed to it (onExpulsionAdded).
	f.mod.Objects = &targetPusher{pushes: make(chan pushed, testPushBuffer)}
	f.mod.ready = make(chan struct{})
	close(f.mod.ready)
	f.nodes.linked = []*astral.Identity{f.joiner}
	// why: Run adds the active contract to the set before ready.
	f.add(t, f.mod.ActiveContract())
	return f
}

// add adds obj to the set and returns its ID.
func (f *carryFixture) add(t *testing.T, obj astral.Object) *astral.ObjectID {
	t.Helper()
	id, err := f.mod.swarmState.Add(f.mod.ctx, obj)
	if err != nil {
		t.Fatalf("add a %v: %v", obj.ObjectType(), err)
	}
	return id
}

// member adds a membership of a new node to the set and returns the node.
func (f *carryFixture) member(t *testing.T) *astral.Identity {
	t.Helper()
	id := astral.GenerateIdentity()
	f.add(t, nodeContract(f.userID, id))
	return id
}

// carry routes user.carry_join for powers from caller over the network and
// returns what the op answered.
func (f *carryFixture) carry(t *testing.T, caller *astral.Identity, powers string) []astral.Object {
	t.Helper()
	q := query.New(caller, f.nodeID, user.OpCarryJoin+"?powers="+powers, nil)
	objs, err := routeOp(t, f.mod.OpCarryJoin, q, astral.OriginNetwork, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// requireUnchanged fails unless the set holds the entries ids, in order.
func (f *carryFixture) requireUnchanged(t *testing.T, ids []*astral.ObjectID) {
	t.Helper()
	if got := SwarmIDsForTest(f.mod.swarmState); !slices.EqualFunc(got, ids, (*astral.ObjectID).IsEqual) {
		t.Fatalf("the set holds %v; want %v, nothing filed", got, ids)
	}
}

// requireFiled fails unless objs are this node's membership, an open join
// request this node carries for joiner for powers, the proposal joinProposal
// builds for it, and the end of a caller that sends no signature, and the set
// holds the request and the proposal. It returns the request and the
// proposal.
//
// note: the caller of carry sends nothing, so the op ends when it reads no
// signature.
func (f *carryFixture) requireFiled(t *testing.T, objs []astral.Object, joiner *astral.Identity, powers string) (*user.SignedJoinRequest, *user.SignedContractProposal) {
	t.Helper()
	if len(objs) != 4 {
		t.Fatalf("answered %v; want the membership, a request, a proposal and an end", objs)
	}
	f.requireCarrierMembership(t, objs[0])
	r, p := f.requireJoin(t, objs[1:3], joiner, powers)
	if e, ok := objs[3].(astral.Error); !ok || e.Error() != io.ErrUnexpectedEOF.Error() {
		t.Fatalf("ended with %v; want %v", objs[3], io.ErrUnexpectedEOF)
	}
	return r, p
}

// requireJoin fails unless objs are an open join request this node carries
// for joiner for powers and the proposal joinProposal builds for it, and the set
// holds both. It returns the request and the proposal.
func (f *carryFixture) requireJoin(t *testing.T, objs []astral.Object, joiner *astral.Identity, powers string) (*user.SignedJoinRequest, *user.SignedContractProposal) {
	t.Helper()
	if len(objs) != 2 {
		t.Fatalf("got %v; want a request and a proposal", objs)
	}
	r, ok := objs[0].(*user.SignedJoinRequest)
	if !ok || r.IsNil() || !r.Joiner.IsEqual(joiner) || !r.Carrier.IsEqual(f.nodeID) || string(r.Powers) != powers {
		t.Fatalf("got %v; want a join request of %v for %q carried by %v", objs[0], joiner, powers, f.nodeID)
	}
	if !user.ValidRequestTimeout(r.FiledAt, r.Timeout) || !time.Now().Before(r.Timeout.Time()) {
		t.Fatalf("the request is open from %v to %v; want open now", r.FiledAt, r.Timeout)
	}
	p, ok := objs[1].(*user.SignedContractProposal)
	if !ok || p.IsNil() {
		t.Fatalf("got %v; want a proposal", objs[1])
	}
	body, err := joinProposal(f.userID, mustID(t, r), r.JoinRequest)
	if err != nil {
		t.Fatal(err)
	}
	if !mustID(t, p.ContractProposal).IsEqual(mustID(t, body)) {
		t.Fatalf("proposed %+v; want %+v", p.Contract, body.Contract)
	}
	for _, obj := range []astral.Object{r, p} {
		if !f.mod.swarmState.Has(mustID(t, obj)) {
			t.Fatalf("the set does not hold the %v", obj.ObjectType())
		}
	}
	return r, p
}

// requireCarrierMembership fails unless obj is the active contract.
func (f *carryFixture) requireCarrierMembership(t *testing.T, obj astral.Object) {
	t.Helper()
	sc, ok := obj.(*auth.SignedContract)
	if !ok || !mustID(t, sc).IsEqual(mustID(t, f.mod.ActiveContract())) {
		t.Fatalf("answered %v first; want the membership of the carrier", obj)
	}
}

// joinRequestAt returns a join request carrier carries for joiner for powers,
// filed at filedAt and open for user.RequestTimeout, with the marker
// signature.
func joinRequestAt(carrier, joiner *astral.Identity, powers string, filedAt time.Time) *user.SignedJoinRequest {
	at := astral.Time(filedAt)
	return &user.SignedJoinRequest{JoinRequest: &user.JoinRequest{
		Joiner: joiner, Carrier: carrier, Powers: astral.String8(powers), FiledAt: at, Timeout: user.RequestDeadline(at),
	}, CarrierSig: validSig()}
}

// expiredAt is a filing time whose request has expired.
func expiredAt() time.Time { return time.Now().Add(-2 * user.RequestTimeout) }

// TestCarryJoinHandsOverExistingMembership: a caller whose membership the set
// holds gets this node's membership, then its own membership that expires
// last, and nothing is filed. An expired membership is handed over to nobody.
func TestCarryJoinHandsOverExistingMembership(t *testing.T) {
	f := newCarryFixture(t)
	f.add(t, nodeContract(f.userID, f.joiner))
	later := nodeContract(f.userID, f.joiner)
	later.ExpiresAt = astral.Time(time.Now().Add(2 * time.Hour))
	f.add(t, later)
	before := SwarmIDsForTest(f.mod.swarmState)

	objs := f.carry(t, f.joiner, "manage_user_data")

	if len(objs) != 3 {
		t.Fatalf("answered %v; want two memberships and eos", objs)
	}
	f.requireCarrierMembership(t, objs[0])
	if sc, ok := objs[1].(*auth.SignedContract); !ok || !mustID(t, sc).IsEqual(mustID(t, later)) {
		t.Fatalf("handed over %v; want the membership of the caller that expires last", objs[1])
	}
	if _, ok := objs[2].(*astral.EOS); !ok {
		t.Fatalf("ended with %v; want eos", objs[2])
	}
	f.requireUnchanged(t, before)

	expired := nodeContract(f.userID, astral.GenerateIdentity())
	expired.ExpiresAt = astral.Time(time.Now().Add(-time.Minute))
	f.add(t, expired)
	if m := membershipIn(f.mod.swarmState, expired.Subject, time.Now()); m != nil {
		t.Fatalf("found the expired membership %v in force", mustID(t, m))
	}
}

// TestCarryJoinProposalIssuer: a carrier that holds the manage_swarm power
// proposes a membership issued by itself for no power or manage_user_data
// alone, and one issued by the user for manage_swarm; a carrier without the
// power proposes the user's. The node approves only what it issues: it finds
// no proposal for manage_swarm, and is refused without the power.
func TestCarryJoinProposalIssuer(t *testing.T) {
	for _, c := range []struct {
		name    string
		manager bool
		powers  string
		node    bool
		want    error
	}{
		{"a manager, no power", true, "", true, usermod.ErrJoinerNotSigned},
		{"a manager, manage_user_data", true, "manage_user_data", true, usermod.ErrJoinerNotSigned},
		{"a manager, manage_swarm", true, "manage_swarm", false, usermod.ErrNoJoinProposal},
		{"a manager, both powers", true, "manage_swarm,manage_user_data", false, usermod.ErrNoJoinProposal},
		{"no manager, no power", false, "", false, usermod.ErrNoPower},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newJoinAnswerFixture(t)
			if c.manager {
				f.auth.managers = []*astral.Identity{f.nodeID}
			}

			objs := f.carry(t, f.joiner, c.powers)

			p, ok := objs[2].(*user.SignedContractProposal)
			if !ok {
				t.Fatalf("answered %v; want a proposal third", objs)
			}
			if got := p.Contract.Issuer.IsEqual(f.nodeID); got != c.node {
				t.Fatalf("issued by %v; want the node %v", p.Contract.Issuer, c.node)
			}
			id := mustID(t, objs[1])
			if _, err := f.mod.AnswerAs(f.mod.ctx, f.nodeID, id, true); !errors.Is(err, c.want) {
				t.Fatalf("AnswerAs as the node = %v; want %v", err, c.want)
			}
		})
	}
}

// TestCarryJoinSendsTheIssuerLink: a carrier whose membership a manager node
// issued sends, before it, the manager's membership by the user that expires
// last, and no contract that is not a membership.
func TestCarryJoinSendsTheIssuerLink(t *testing.T) {
	f := newCarryFixture(t)
	manager := astral.GenerateIdentity()
	active := nodeContract(manager, f.nodeID)
	if err := setActive(f.mod, f.userID, active); err != nil {
		t.Fatal(err)
	}
	early := contractWith(f.userID, manager, user.MemberAction{}.ObjectType(), manageSwarmAction)
	last := contractWith(f.userID, manager, user.MemberAction{}.ObjectType(), manageSwarmAction)
	last.ExpiresAt = astral.Time(time.Now().Add(2 * time.Hour))
	power := contractWith(f.userID, manager, manageSwarmAction)
	power.ExpiresAt = astral.Time(time.Now().Add(3 * time.Hour))
	for _, sc := range []*auth.SignedContract{early, last, power} {
		f.auth.seed(sc)
	}

	objs := f.carry(t, f.joiner, "")

	if len(objs) < 2 || !mustID(t, objs[0]).IsEqual(mustID(t, last)) || !mustID(t, objs[1]).IsEqual(mustID(t, active)) {
		t.Fatalf("answered %v; want the manager's membership that expires last, then the carrier's", objs)
	}
}

// TestCarryJoinReusesOpenRequest: a call files a request and its proposal
// only when the set lacks them: a second call answers the same two, a call
// after a crash between the two files only the proposal, and an expired
// request or one for other powers is not reused.
func TestCarryJoinReusesOpenRequest(t *testing.T) {
	t.Run("a second call", func(t *testing.T) {
		f := newCarryFixture(t)
		r, p := f.requireFiled(t, f.carry(t, f.joiner, ""), f.joiner, "")
		filed := SwarmIDsForTest(f.mod.swarmState)

		again, againP := f.requireFiled(t, f.carry(t, f.joiner, ""), f.joiner, "")

		if !mustID(t, again).IsEqual(mustID(t, r)) || !mustID(t, againP).IsEqual(mustID(t, p)) {
			t.Fatal("the second call answered another request or proposal")
		}
		f.requireUnchanged(t, filed)
	})
	t.Run("a request without its proposal", func(t *testing.T) {
		f := newCarryFixture(t)
		own := f.add(t, joinRequestAt(f.nodeID, f.joiner, "", time.Now()))
		before := len(SwarmIDsForTest(f.mod.swarmState))

		r, _ := f.requireFiled(t, f.carry(t, f.joiner, ""), f.joiner, "")

		if !mustID(t, r).IsEqual(own) {
			t.Fatalf("answered the request %v; want the open one %v", mustID(t, r), own)
		}
		if n := len(SwarmIDsForTest(f.mod.swarmState)); n != before+1 {
			t.Fatalf("the set grew by %d entries; want the proposal alone", n-before)
		}
	})
	for _, old := range []struct {
		name    string
		powers  string
		filedAt time.Time
	}{
		{"an expired request", "", expiredAt()},
		{"a request for other powers", "manage_user_data", time.Now()},
	} {
		t.Run(old.name, func(t *testing.T) {
			f := newCarryFixture(t)
			id := f.add(t, joinRequestAt(f.nodeID, f.joiner, old.powers, old.filedAt))

			r, _ := f.requireFiled(t, f.carry(t, f.joiner, ""), f.joiner, "")

			if mustID(t, r).IsEqual(id) || !f.mod.swarmState.Has(id) {
				t.Fatal("reused the old request, or it left the set")
			}
		})
	}
}

// TestCarryJoinRefusesMemberAndExpelled: a caller without a link, a member
// whose membership the set lacks and an expelled caller, even one whose
// membership the set holds, are refused, as is every caller of an unclaimed
// node. Nothing is filed.
func TestCarryJoinRefusesMemberAndExpelled(t *testing.T) {
	expel := func(t *testing.T, f *carryFixture) {
		f.add(t, sampleSignedValid(f.userID, f.joiner))
	}
	for _, c := range []struct {
		name   string
		caller func(t *testing.T, f *carryFixture) *astral.Identity
		want   error
	}{
		{"a caller without a link", func(*testing.T, *carryFixture) *astral.Identity {
			return astral.GenerateIdentity()
		}, auth.ErrNotPermitted},
		{"a member whose membership the set lacks", func(_ *testing.T, f *carryFixture) *astral.Identity {
			f.auth.seed(nodeContract(f.userID, f.joiner))
			return f.joiner
		}, usermod.ErrAlreadyMember},
		{"an expelled caller", func(t *testing.T, f *carryFixture) *astral.Identity {
			expel(t, f)
			return f.joiner
		}, user.ErrExpelled},
		{"an expelled caller with a membership", func(t *testing.T, f *carryFixture) *astral.Identity {
			f.add(t, nodeContract(f.userID, f.joiner))
			expel(t, f)
			return f.joiner
		}, user.ErrExpelled},
		{"a caller of an unclaimed node", func(t *testing.T, f *carryFixture) *astral.Identity {
			if err := f.mod.config.ActiveContract.Clear(f.mod.ctx); err != nil {
				t.Fatal(err)
			}
			return f.joiner
		}, user.ErrNoActiveContract},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newCarryFixture(t)
			caller := c.caller(t, f)
			before := SwarmIDsForTest(f.mod.swarmState)

			requireRefusal(t, f.carry(t, caller, ""), c.want.Error())
			f.requireUnchanged(t, before)
		})
	}
}

// TestProposalBodyCanonicalForRequest: the proposal of a join request is a
// function of the request and its entry ID alone: the user admits the joiner
// with the asked powers and nothing else, for the request, until a year after
// it was filed, and the carrier proposes it. Another request gets another body.
func TestProposalBodyCanonicalForRequest(t *testing.T) {
	userID, carrier, joiner := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	r := joinRequestAt(carrier, joiner, "manage_user_data", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	id := mustID(t, r)

	p, err := joinProposal(userID, id, r.JoinRequest)
	if err != nil {
		t.Fatal(err)
	}
	again, err := joinProposal(userID, id, r.JoinRequest)
	if err != nil {
		t.Fatal(err)
	}
	if !mustID(t, p).IsEqual(mustID(t, again)) {
		t.Fatal("two builds of the proposal of one request differ")
	}

	c := p.Contract
	switch {
	case !c.Issuer.IsEqual(userID) || !c.Subject.IsEqual(joiner):
		t.Fatalf("proposed %v -> %v; want %v -> %v", c.Issuer, c.Subject, userID, joiner)
	case len(c.Permits) != 2 || !user.IsMembership(c) || len(c.HasPermit(user.ManageUserDataAction{}.ObjectType())) == 0:
		t.Fatalf("proposed the permits %v; want the member and manage_user_data permits", c.Permits)
	case c.RequestID == nil || !c.RequestID.IsEqual(id):
		t.Fatalf("proposed for the request %v; want %v", c.RequestID, id)
	case !c.ExpiresAt.Time().Equal(r.FiledAt.Time().Add(usermod.DefaultContractValidity)):
		t.Fatalf("proposed until %v; want a year after %v", c.ExpiresAt, r.FiledAt)
	case !p.ProposedBy.IsEqual(carrier):
		t.Fatalf("proposed by %v; want the carrier %v", p.ProposedBy, carrier)
	}

	other := joinRequestAt(carrier, joiner, "manage_user_data", r.FiledAt.Time().Add(time.Second))
	otherP, err := joinProposal(userID, mustID(t, other), other.JoinRequest)
	if err != nil {
		t.Fatal(err)
	}
	if mustID(t, otherP).IsEqual(mustID(t, p)) {
		t.Fatal("two requests got one proposal")
	}
}

// TestCarryJoinCapPerCallerAndPerCarrier: a new request is refused when this
// node carries maxOpenJoinRequestsPerCaller open requests for the caller, or
// maxOpenJoinRequestsPerCarrier open requests in all. A request of another
// carrier and an expired request count toward no cap, and an open request is
// still reused.
func TestCarryJoinCapPerCallerAndPerCarrier(t *testing.T) {
	// note: reuse answers an open request for the asked powers, so the requests
	// that fill the per-caller cap are for other powers.
	openAt := func(i int) time.Time { return time.Now().Add(-time.Duration(i) * time.Second) }
	t.Run("the open requests this node carries for the caller", func(t *testing.T) {
		f := newCarryFixture(t)
		for i := range maxOpenJoinRequestsPerCaller {
			f.add(t, joinRequestAt(f.nodeID, f.joiner, "manage_user_data", openAt(i)))
		}
		before := SwarmIDsForTest(f.mod.swarmState)

		requireRefusal(t, f.carry(t, f.joiner, ""), usermod.ErrTooManyJoinRequests.Error())
		f.requireUnchanged(t, before)
	})
	t.Run("the open requests of other carriers", func(t *testing.T) {
		f := newCarryFixture(t)
		for range maxOpenJoinRequestsPerCaller {
			f.add(t, joinRequestAt(f.member(t), f.joiner, "", time.Now()))
		}

		f.requireFiled(t, f.carry(t, f.joiner, ""), f.joiner, "")
	})
	t.Run("an expired request of the caller", func(t *testing.T) {
		f := newCarryFixture(t)
		f.add(t, joinRequestAt(f.nodeID, f.joiner, "manage_user_data", expiredAt()))
		for i := range maxOpenJoinRequestsPerCaller - 1 {
			f.add(t, joinRequestAt(f.nodeID, f.joiner, "manage_user_data", openAt(i)))
		}

		f.requireFiled(t, f.carry(t, f.joiner, ""), f.joiner, "")
	})
	t.Run("the open requests of the carrier", func(t *testing.T) {
		f := newCarryFixture(t)
		f.add(t, joinRequestAt(f.nodeID, astral.GenerateIdentity(), "", expiredAt()))
		for range maxOpenJoinRequestsPerCarrier - 1 {
			f.add(t, joinRequestAt(f.nodeID, astral.GenerateIdentity(), "", time.Now()))
		}
		own := f.add(t, joinRequestAt(f.nodeID, f.joiner, "", time.Now()))
		newcomer := astral.GenerateIdentity()
		f.nodes.linked = append(f.nodes.linked, newcomer)
		before := SwarmIDsForTest(f.mod.swarmState)

		requireRefusal(t, f.carry(t, newcomer, ""), usermod.ErrTooManyJoinRequests.Error())
		f.requireUnchanged(t, before)

		r, _ := f.requireFiled(t, f.carry(t, f.joiner, ""), f.joiner, "")
		if !mustID(t, r).IsEqual(own) {
			t.Fatalf("answered the request %v; want the open one %v", mustID(t, r), own)
		}
	})
}

// slowCrypto signs with the marker signature after a pause, so calls that
// run at once all look the set up before the first of them files.
type slowCrypto struct{ signingCrypto }

func (c slowCrypto) Sign(ctx *astral.Context, key *crypto.PublicKey, obj crypto.SignableTextObject) (*crypto.Signature, error) {
	time.Sleep(20 * time.Millisecond)
	return c.signingCrypto.Sign(ctx, key, obj)
}

// carryAtOnce runs carryJoin for powers for each of joiners at once, with
// slowCrypto, and returns what each call returned, in the order of joiners.
//
// why carryJoin: t.Fatal, which the op route calls, runs on the test
// goroutine alone; carryJoin holds the lock.
func (f *carryFixture) carryAtOnce(joiners []*astral.Identity, powers string) ([]carriedJoin, []error) {
	f.mod.Crypto = slowCrypto{}
	joins := make([]carriedJoin, len(joiners))
	errs := make([]error, len(joiners))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, joiner := range joiners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			joins[i], errs[i] = f.mod.carryJoin(f.mod.ctx, joiner, powers)
		}()
	}
	close(start)
	wg.Wait()
	return joins, errs
}

// TestCarryJoinFilesOnceForCallsAtOnce: calls that run at once file what one
// call files. Calls for one joiner answer one request and one proposal, and
// calls for new joiners one request below the carrier cap file one request.
func TestCarryJoinFilesOnceForCallsAtOnce(t *testing.T) {
	const calls = 8
	t.Run("one joiner", func(t *testing.T) {
		f := newCarryFixture(t)
		before := len(SwarmIDsForTest(f.mod.swarmState))

		joins, errs := f.carryAtOnce(slices.Repeat([]*astral.Identity{f.joiner}, calls), "")

		first := joins[0]
		for i, join := range joins {
			if errs[i] != nil || join.request == nil || join.proposal == nil ||
				!mustID(t, join.request).IsEqual(mustID(t, first.request)) ||
				!mustID(t, join.proposal).IsEqual(mustID(t, first.proposal)) {
				t.Fatalf("call %d returned another request or proposal than the first call, or %v", i, errs[i])
			}
		}
		f.requireJoin(t, []astral.Object{first.request, first.proposal}, f.joiner, "")
		if n := len(SwarmIDsForTest(f.mod.swarmState)) - before; n != 2 {
			t.Fatalf("the set grew by %d entries; want one request and one proposal", n)
		}
	})
	t.Run("new joiners at the carrier cap", func(t *testing.T) {
		f := newCarryFixture(t)
		for range maxOpenJoinRequestsPerCarrier - 1 {
			f.add(t, joinRequestAt(f.nodeID, astral.GenerateIdentity(), "", time.Now()))
		}
		joiners := make([]*astral.Identity, calls)
		for i := range joiners {
			joiners[i] = astral.GenerateIdentity()
		}
		before := len(SwarmIDsForTest(f.mod.swarmState))

		_, errs := f.carryAtOnce(joiners, "")

		filed := 0
		for i, err := range errs {
			switch {
			case err == nil:
				filed++
			case !errors.Is(err, usermod.ErrTooManyJoinRequests):
				t.Fatalf("call %d returned %v; want a request or %v", i, err, usermod.ErrTooManyJoinRequests)
			}
		}
		if n := len(SwarmIDsForTest(f.mod.swarmState)) - before; filed != 1 || n != 2 {
			t.Fatalf("%d calls filed and the set grew by %d entries; want one request and its proposal", filed, n)
		}
	})
}

// carryRig runs user.carry_join from the network over a pipe, as the
// joiner's end of the stream. objs carries what the op sends and closes when
// the stream ends; reported holds the op's own outcome.
type carryRig struct {
	in       io.WriteCloser
	objs     chan astral.Object
	reported chan error
}

// startCarry starts user.carry_join for powers from caller.
func (f *carryFixture) startCarry(t *testing.T, caller *astral.Identity, powers string) *carryRig {
	t.Helper()

	op, err := routing.NewOp(f.mod.OpCarryJoin)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	rig := &carryRig{objs: make(chan astral.Object), reported: make(chan error, 1)}
	op.LogFunc = func(r *routing.Report) { rig.reported <- r.Err }

	q := astral.Launch(query.New(caller, f.nodeID, user.OpCarryJoin+"?powers="+powers, nil))
	q.Extra.Set("origin", astral.OriginNetwork)
	outReader, outWriter := io.Pipe()
	if rig.in, err = op.RouteQuery(astral.NewContext(nil), q, outWriter); err != nil {
		t.Fatalf("route: %v", err)
	}
	t.Cleanup(func() {
		rig.in.Close()
		outReader.Close()
	})

	go func() {
		defer close(rig.objs)
		receiver := channel.NewReceiver(outReader)
		for {
			obj, err := receiver.Receive()
			if err != nil {
				return
			}
			rig.objs <- obj
		}
	}()
	return rig
}

// next returns the next object the op sends.
func (rig *carryRig) next(t *testing.T) astral.Object {
	t.Helper()
	select {
	case obj, ok := <-rig.objs:
		if !ok {
			t.Fatal("the stream ended")
		}
		return obj
	case <-time.After(effectTimeout):
		t.Fatal("the op sent nothing")
		return nil
	}
}

// send writes obj to the op.
func (rig *carryRig) send(t *testing.T, obj astral.Object) {
	t.Helper()
	if err := channel.NewSender(rig.in).Send(obj); err != nil {
		t.Fatalf("send a %v: %v", obj.ObjectType(), err)
	}
}

// requireEnd fails unless the op returns nil and sends nothing more.
func (rig *carryRig) requireEnd(t *testing.T) {
	t.Helper()
	select {
	case err := <-rig.reported:
		if err != nil {
			t.Fatalf("the op returned %v; want nil", err)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the op did not return")
	}
	if obj, ok := <-rig.objs; ok {
		t.Fatalf("the op sent %v at its end", obj)
	}
}

// requireSame fails unless got is the entry want.
func requireSame(t *testing.T, got, want astral.Object) {
	t.Helper()
	if !mustID(t, got).IsEqual(mustID(t, want)) {
		t.Fatalf("got %v %v; want %v %v", got.ObjectType(), mustID(t, got), want.ObjectType(), mustID(t, want))
	}
}

// joinerSignature returns the signature sig of joiner on the proposal p.
func joinerSignature(t *testing.T, joiner *astral.Identity, p *user.SignedContractProposal, sig *crypto.Signature) *user.ContractSignature {
	return &user.ContractSignature{ProposalID: mustID(t, p), Signer: joiner, Sig: sig}
}

// signaturesBy returns the signatures of signer on the proposal p in the set.
func (f *carryFixture) signaturesBy(t *testing.T, p *user.SignedContractProposal, signer *astral.Identity) (found []*user.ContractSignature) {
	t.Helper()
	id := mustID(t, p)
	f.mod.swarmState.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		if s, ok := obj.(*user.ContractSignature); ok && s.ProposalID.IsEqual(id) && s.Signer.IsEqual(signer) {
			found = append(found, s)
		}
		return true
	})
	return found
}

// startAsked starts user.carry_join for powers from the joiner and reads the
// carrier's membership, the request and the proposal. It returns the rig, the
// request and the proposal.
func (f *carryFixture) startAsked(t *testing.T, powers string) (*carryRig, *user.SignedJoinRequest, *user.SignedContractProposal) {
	t.Helper()
	rig := f.startCarry(t, f.joiner, powers)
	f.requireCarrierMembership(t, rig.next(t))
	r, p := f.requireJoin(t, []astral.Object{rig.next(t), rig.next(t)}, f.joiner, powers)
	return rig, r, p
}

// TestSignatureAlreadyInSetSkipsAsk: a call for a request whose proposal the
// joiner has signed sends no proposal and reads no signature. It streams the
// joiner's signature among the answers and waits on the request, and the set
// is unchanged.
func TestSignatureAlreadyInSetSkipsAsk(t *testing.T) {
	f := newCarryFixture(t)
	r, p := f.requireFiled(t, f.carry(t, f.joiner, ""), f.joiner, "")
	signed := joinerSignature(t, f.joiner, p, validSig())
	f.add(t, signed)
	before := SwarmIDsForTest(f.mod.swarmState)

	rig := f.startCarry(t, f.joiner, "")

	f.requireCarrierMembership(t, rig.next(t))
	requireSame(t, rig.next(t), r)
	requireSame(t, rig.next(t), signed)
	rig.in.Close()
	rig.requireEnd(t)
	f.requireUnchanged(t, before)
}

// TestJoinerSignatureAddedOnce: the joiner's reply to the proposal enters the
// set as the joiner's signature on the proposal, and the op streams it. Of
// two calls that ask the joiner at once, each answered with other bytes, the
// set keeps the reply that entered first.
func TestJoinerSignatureAddedOnce(t *testing.T) {
	t.Run("a reply", func(t *testing.T) {
		f := newCarryFixture(t)
		rig, _, p := f.startAsked(t, "")

		rig.send(t, validSig())

		signed := joinerSignature(t, f.joiner, p, validSig())
		requireSame(t, rig.next(t), signed)
		if got := f.signaturesBy(t, p, f.joiner); len(got) != 1 {
			t.Fatalf("the set holds %d signatures of the joiner; want one", len(got))
		}
	})
	t.Run("calls at once", func(t *testing.T) {
		f := newCarryFixture(t)
		first, _, p := f.startAsked(t, "")
		second, _, again := f.startAsked(t, "")
		requireSame(t, again, p)

		// note: the marker signature verifies under any scheme, so the two
		// replies are two valid entries.
		first.send(t, validSig())
		second.send(t, &crypto.Signature{Scheme: crypto.SchemeBIP137, Data: validSig().Data})
		// why the reads first: each call streams the answers only after it
		// added its reply or found one.
		got, gotAgain := first.next(t), second.next(t)

		kept := f.signaturesBy(t, p, f.joiner)
		if len(kept) != 1 {
			t.Fatalf("the set holds %d signatures of the joiner; want one", len(kept))
		}
		requireSame(t, got, kept[0])
		requireSame(t, gotAgain, kept[0])
	})
}

// TestRefusedReplyAddsNothing: a reply to the proposal that the set refuses
// ends the op with the refusal, and the set is unchanged: admission rejects a
// signature that does not verify against the proposed contract, and the op
// reads only a signature.
func TestRefusedReplyAddsNothing(t *testing.T) {
	for _, c := range []struct {
		name  string
		reply func(p *user.SignedContractProposal) astral.Object
		want  func(reply astral.Object) error
	}{
		{
			"a signature that does not verify",
			func(*user.SignedContractProposal) astral.Object { return forgedSig() },
			func(astral.Object) error { return swarmstate.ErrRejected },
		},
		{
			"an object other than a signature",
			func(p *user.SignedContractProposal) astral.Object { return p },
			func(reply astral.Object) error { return astral.NewErrUnexpectedObject(reply) },
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newCarryFixture(t)
			rig, _, p := f.startAsked(t, "")
			before := SwarmIDsForTest(f.mod.swarmState)
			reply := c.reply(p)

			rig.send(t, reply)

			requireRefusal(t, []astral.Object{rig.next(t)}, c.want(reply).Error())
			rig.requireEnd(t)
			if got := f.signaturesBy(t, p, f.joiner); len(got) != 0 {
				t.Fatalf("the set holds %d signatures of the joiner; want none", len(got))
			}
			f.requireUnchanged(t, before)
		})
	}
}

// TestAwaitEndsOnDisconnect: a joiner that leaves while the op waits on its
// request ends the op, which returns nil and sends nothing more. The request,
// the proposal and the joiner's signature stay in the set for a later call.
func TestAwaitEndsOnDisconnect(t *testing.T) {
	f := newCarryFixture(t)
	rig, r, p := f.startAsked(t, "")
	rig.send(t, validSig())
	signed := rig.next(t)

	rig.in.Close()

	rig.requireEnd(t)
	for _, obj := range []astral.Object{r, p, signed} {
		if !f.mod.swarmState.Has(mustID(t, obj)) {
			t.Fatalf("the set does not hold the %v", obj.ObjectType())
		}
	}
}

// TestExpiredReturnsError: a request whose timeout passes while the op waits
// on it ends the op with ErrRequestExpired and no membership.
func TestExpiredReturnsError(t *testing.T) {
	f := newCarryFixture(t)
	// why two seconds: the call must find the request open to wait on it.
	own := joinRequestAt(f.nodeID, f.joiner, "", time.Now().Add(2*time.Second-user.RequestTimeout))
	f.add(t, own)

	rig, r, _ := f.startAsked(t, "")
	requireSame(t, r, own)
	rig.send(t, validSig())
	rig.next(t)

	requireRefusal(t, []astral.Object{rig.next(t)}, usermod.ErrRequestExpired.Error())
	rig.requireEnd(t)
}

// TestCarryJoinStreamsAnswersUntilMembership: the op streams each answer to
// the request as it enters the set, but a proposal: a Decline ends no wait,
// and a proposal of another member is not sent. The membership of the joiner
// for the request ends the stream, before EOS.
func TestCarryJoinStreamsAnswersUntilMembership(t *testing.T) {
	f := newCarryFixture(t)
	rig, r, p := f.startAsked(t, "")
	rig.send(t, validSig())
	rig.next(t)

	decline := &user.SignedDecline{Decline: user.NewDecline(f.nodeID, mustID(t, r)), IssuerSig: validSig()}
	f.add(t, decline)
	requireSame(t, rig.next(t), decline)

	f.add(t, &user.SignedContractProposal{
		ContractProposal: &user.ContractProposal{Contract: p.Contract, ProposedBy: f.member(t)},
		ProposedBySig:    validSig(),
	})
	m := &auth.SignedContract{Contract: p.Contract, IssuerSig: validSig(), SubjectSig: validSig()}
	f.add(t, m)

	requireSame(t, rig.next(t), m)
	if obj := rig.next(t); obj.ObjectType() != (&astral.EOS{}).ObjectType() {
		t.Fatalf("ended with %v; want eos", obj)
	}
	rig.requireEnd(t)
}
