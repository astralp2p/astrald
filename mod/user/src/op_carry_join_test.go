package user

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// carryFixture is a claimed carrier whose SwarmState holds its own
// membership, whose crypto signs with the marker signature, and which is
// linked to joiner alone.
type carryFixture struct {
	*storeFixture
	joiner *astral.Identity
}

func newCarryFixture(t *testing.T) *carryFixture {
	t.Helper()
	f := &carryFixture{storeFixture: newStoreFixture(t, true), joiner: astral.GenerateIdentity()}
	f.mod.Crypto = signingCrypto{}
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

// carry routes user.carry_join at tier from caller over the network and
// returns what the op answered.
func (f *carryFixture) carry(t *testing.T, caller *astral.Identity, tier user.Tier) []astral.Object {
	t.Helper()
	q := query.New(caller, f.nodeID, user.OpCarryJoin+"?tier="+tier.String(), nil)
	objs, err := routeOp(t, f.mod.OpCarryJoin, q, astral.OriginNetwork, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// requireUnchanged fails unless the set holds the entries ids, in order.
func (f *carryFixture) requireUnchanged(t *testing.T, ids []*astral.ObjectID) {
	t.Helper()
	if got := f.mod.swarmState.IDs(); !slices.EqualFunc(got, ids, (*astral.ObjectID).IsEqual) {
		t.Fatalf("the set holds %v; want %v, nothing filed", got, ids)
	}
}

// requireFiled fails unless objs are this node's membership, an open join
// request this node carries for joiner at tier, the proposal joinProposal
// builds for it, and EOS, and the set holds the request and the proposal. It
// returns the request and the proposal.
func (f *carryFixture) requireFiled(t *testing.T, objs []astral.Object, joiner *astral.Identity, tier user.Tier) (*user.SignedJoinRequest, *user.SignedContractProposal) {
	t.Helper()
	if len(objs) != 4 {
		t.Fatalf("answered %v; want the membership, a request, a proposal and eos", objs)
	}
	f.requireCarrierMembership(t, objs[0])
	r, ok := objs[1].(*user.SignedJoinRequest)
	if !ok || r.IsNil() || !r.Joiner.IsEqual(joiner) || !r.Carrier.IsEqual(f.nodeID) || r.Tier != tier {
		t.Fatalf("answered %v; want a join request of %v at %v carried by %v", objs[1], joiner, tier, f.nodeID)
	}
	if !user.ValidRequestTimeout(r.FiledAt, r.Timeout) || !time.Now().Before(r.Timeout.Time()) {
		t.Fatalf("the request is open from %v to %v; want open now", r.FiledAt, r.Timeout)
	}
	p, ok := objs[2].(*user.SignedContractProposal)
	if !ok || p.IsNil() {
		t.Fatalf("answered %v; want a proposal", objs[2])
	}
	body, err := joinProposal(f.userID, mustID(t, r), r.JoinRequest)
	if err != nil {
		t.Fatal(err)
	}
	if !mustID(t, p.ContractProposal).IsEqual(mustID(t, body)) {
		t.Fatalf("proposed %+v; want %+v", p.Contract, body.Contract)
	}
	if _, ok := objs[3].(*astral.EOS); !ok {
		t.Fatalf("ended with %v; want eos", objs[3])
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

// joinRequestAt returns a join request carrier carries for joiner at tier,
// filed at filedAt and open for user.RequestTimeout, with the marker
// signature.
func joinRequestAt(carrier, joiner *astral.Identity, tier user.Tier, filedAt time.Time) *user.SignedJoinRequest {
	at := astral.Time(filedAt)
	return &user.SignedJoinRequest{JoinRequest: &user.JoinRequest{
		Joiner: joiner, Carrier: carrier, Tier: tier, FiledAt: at, Timeout: user.RequestDeadline(at),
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
	before := f.mod.swarmState.IDs()

	objs := f.carry(t, f.joiner, user.TierTrusted)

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

// TestCarryJoinReusesOpenRequest: a call files a request and its proposal
// only when the set lacks them: a second call answers the same two, a call
// after a crash between the two files only the proposal, and an expired
// request or one at another tier is not reused.
func TestCarryJoinReusesOpenRequest(t *testing.T) {
	t.Run("a second call", func(t *testing.T) {
		f := newCarryFixture(t)
		r, p := f.requireFiled(t, f.carry(t, f.joiner, user.TierMember), f.joiner, user.TierMember)
		filed := f.mod.swarmState.IDs()

		again, againP := f.requireFiled(t, f.carry(t, f.joiner, user.TierMember), f.joiner, user.TierMember)

		if !mustID(t, again).IsEqual(mustID(t, r)) || !mustID(t, againP).IsEqual(mustID(t, p)) {
			t.Fatal("the second call answered another request or proposal")
		}
		f.requireUnchanged(t, filed)
	})
	t.Run("a request without its proposal", func(t *testing.T) {
		f := newCarryFixture(t)
		own := f.add(t, joinRequestAt(f.nodeID, f.joiner, user.TierMember, time.Now()))
		before := len(f.mod.swarmState.IDs())

		r, _ := f.requireFiled(t, f.carry(t, f.joiner, user.TierMember), f.joiner, user.TierMember)

		if !mustID(t, r).IsEqual(own) {
			t.Fatalf("answered the request %v; want the open one %v", mustID(t, r), own)
		}
		if n := len(f.mod.swarmState.IDs()); n != before+1 {
			t.Fatalf("the set grew by %d entries; want the proposal alone", n-before)
		}
	})
	for _, old := range []struct {
		name    string
		tier    user.Tier
		filedAt time.Time
	}{
		{"an expired request", user.TierMember, expiredAt()},
		{"a request at another tier", user.TierTrusted, time.Now()},
	} {
		t.Run(old.name, func(t *testing.T) {
			f := newCarryFixture(t)
			id := f.add(t, joinRequestAt(f.nodeID, f.joiner, old.tier, old.filedAt))

			r, _ := f.requireFiled(t, f.carry(t, f.joiner, user.TierMember), f.joiner, user.TierMember)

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
			before := f.mod.swarmState.IDs()

			requireRefusal(t, f.carry(t, caller, user.TierMember), c.want.Error())
			f.requireUnchanged(t, before)
		})
	}
}

// TestProposalBodyCanonicalForRequest: the proposal of a join request is a
// function of the request and its entry ID alone: the user admits the joiner
// at the asked tier and nothing else, for the request, until a year after it
// was filed, and the carrier proposes it. Another request gets another body.
func TestProposalBodyCanonicalForRequest(t *testing.T) {
	userID, carrier, joiner := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	r := joinRequestAt(carrier, joiner, user.TierTrusted, time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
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
	case !user.TierOnly(c, user.TierTrusted):
		t.Fatalf("proposed the permits %v; want %v alone", c.Permits, user.TierTrusted)
	case c.RequestID == nil || !c.RequestID.IsEqual(id):
		t.Fatalf("proposed for the request %v; want %v", c.RequestID, id)
	case !c.ExpiresAt.Time().Equal(r.FiledAt.Time().Add(usermod.DefaultContractValidity)):
		t.Fatalf("proposed until %v; want a year after %v", c.ExpiresAt, r.FiledAt)
	case !p.ProposedBy.IsEqual(carrier):
		t.Fatalf("proposed by %v; want the carrier %v", p.ProposedBy, carrier)
	}

	other := joinRequestAt(carrier, joiner, user.TierTrusted, r.FiledAt.Time().Add(time.Second))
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
	// note: reuse answers an open request at the asked tier, so the requests
	// that fill the per-caller cap are at another tier.
	openAt := func(i int) time.Time { return time.Now().Add(-time.Duration(i) * time.Second) }
	t.Run("the open requests this node carries for the caller", func(t *testing.T) {
		f := newCarryFixture(t)
		for i := range maxOpenJoinRequestsPerCaller {
			f.add(t, joinRequestAt(f.nodeID, f.joiner, user.TierTrusted, openAt(i)))
		}
		before := f.mod.swarmState.IDs()

		requireRefusal(t, f.carry(t, f.joiner, user.TierMember), usermod.ErrTooManyJoinRequests.Error())
		f.requireUnchanged(t, before)
	})
	t.Run("the open requests of other carriers", func(t *testing.T) {
		f := newCarryFixture(t)
		for range maxOpenJoinRequestsPerCaller {
			f.add(t, joinRequestAt(f.member(t), f.joiner, user.TierMember, time.Now()))
		}

		f.requireFiled(t, f.carry(t, f.joiner, user.TierMember), f.joiner, user.TierMember)
	})
	t.Run("an expired request of the caller", func(t *testing.T) {
		f := newCarryFixture(t)
		f.add(t, joinRequestAt(f.nodeID, f.joiner, user.TierTrusted, expiredAt()))
		for i := range maxOpenJoinRequestsPerCaller - 1 {
			f.add(t, joinRequestAt(f.nodeID, f.joiner, user.TierTrusted, openAt(i)))
		}

		f.requireFiled(t, f.carry(t, f.joiner, user.TierMember), f.joiner, user.TierMember)
	})
	t.Run("the open requests of the carrier", func(t *testing.T) {
		f := newCarryFixture(t)
		f.add(t, joinRequestAt(f.nodeID, astral.GenerateIdentity(), user.TierMember, expiredAt()))
		for range maxOpenJoinRequestsPerCarrier - 1 {
			f.add(t, joinRequestAt(f.nodeID, astral.GenerateIdentity(), user.TierMember, time.Now()))
		}
		own := f.add(t, joinRequestAt(f.nodeID, f.joiner, user.TierMember, time.Now()))
		newcomer := astral.GenerateIdentity()
		f.nodes.linked = append(f.nodes.linked, newcomer)
		before := f.mod.swarmState.IDs()

		requireRefusal(t, f.carry(t, newcomer, user.TierMember), usermod.ErrTooManyJoinRequests.Error())
		f.requireUnchanged(t, before)

		r, _ := f.requireFiled(t, f.carry(t, f.joiner, user.TierMember), f.joiner, user.TierMember)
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

// carryAtOnce runs carryJoin at tier for each of joiners at once, with
// slowCrypto, and returns what each call returned, in the order of joiners.
//
// why carryJoin: t.Fatal, which the op route calls, runs on the test
// goroutine alone; carryJoin holds the lock.
func (f *carryFixture) carryAtOnce(joiners []*astral.Identity, tier user.Tier) ([][]astral.Object, []error) {
	f.mod.Crypto = slowCrypto{}
	objs := make([][]astral.Object, len(joiners))
	errs := make([]error, len(joiners))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, joiner := range joiners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			objs[i], errs[i] = f.mod.carryJoin(f.mod.ctx, joiner, tier)
		}()
	}
	close(start)
	wg.Wait()
	return objs, errs
}

// TestCarryJoinFilesOnceForCallsAtOnce: calls that run at once file what one
// call files. Calls for one joiner answer one request and one proposal, and
// calls for new joiners one request below the carrier cap file one request.
func TestCarryJoinFilesOnceForCallsAtOnce(t *testing.T) {
	const calls = 8
	t.Run("one joiner", func(t *testing.T) {
		f := newCarryFixture(t)
		before := len(f.mod.swarmState.IDs())

		objs, errs := f.carryAtOnce(slices.Repeat([]*astral.Identity{f.joiner}, calls), user.TierMember)

		for i := range calls {
			if errs[i] != nil || !slices.EqualFunc(objs[i], objs[0], func(a, b astral.Object) bool {
				return mustID(t, a).IsEqual(mustID(t, b))
			}) {
				t.Fatalf("call %d returned another request or proposal than the first call, or %v", i, errs[i])
			}
		}
		answer := slices.Concat([]astral.Object{f.mod.ActiveContract()}, objs[0], []astral.Object{&astral.EOS{}})
		f.requireFiled(t, answer, f.joiner, user.TierMember)
		if n := len(f.mod.swarmState.IDs()) - before; n != 2 {
			t.Fatalf("the set grew by %d entries; want one request and one proposal", n)
		}
	})
	t.Run("new joiners at the carrier cap", func(t *testing.T) {
		f := newCarryFixture(t)
		for range maxOpenJoinRequestsPerCarrier - 1 {
			f.add(t, joinRequestAt(f.nodeID, astral.GenerateIdentity(), user.TierMember, time.Now()))
		}
		joiners := make([]*astral.Identity, calls)
		for i := range joiners {
			joiners[i] = astral.GenerateIdentity()
		}
		before := len(f.mod.swarmState.IDs())

		_, errs := f.carryAtOnce(joiners, user.TierMember)

		filed := 0
		for i, err := range errs {
			switch {
			case err == nil:
				filed++
			case !errors.Is(err, usermod.ErrTooManyJoinRequests):
				t.Fatalf("call %d returned %v; want a request or %v", i, err, usermod.ErrTooManyJoinRequests)
			}
		}
		if n := len(f.mod.swarmState.IDs()) - before; filed != 1 || n != 2 {
			t.Fatalf("%d calls filed and the set grew by %d entries; want one request and its proposal", filed, n)
		}
	})
}
