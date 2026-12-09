package swarm

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// stuck blocks until ctx ends and reports that it did.
func stuck(ended chan<- struct{}) func(*astral.Context) error {
	return func(ctx *astral.Context) error {
		<-ctx.Done()
		close(ended)
		return ctx.Err()
	}
}

func finished(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	default:
		t.Errorf("%s was still running when both returned", what)
	}
}

func TestBothReturnsTheMembershipOnceTheAnswerApproved(t *testing.T) {
	want := &auth.SignedContract{}
	m, err := both(astral.NewContext(nil),
		func(*astral.Context) (*auth.SignedContract, error) {
			time.Sleep(10 * time.Millisecond)
			return want, nil
		},
		func(*astral.Context) error { return nil })
	if err != nil || m != want {
		t.Errorf("both = %v, %v; want the membership of the join", m, err)
	}
}

func TestBothEndsTheJoinWhenTheAnswerIsRefused(t *testing.T) {
	refusal := errors.New("not permitted")
	joinEnded := make(chan struct{})
	stop := stuck(joinEnded)

	m, err := both(astral.NewContext(nil),
		func(ctx *astral.Context) (*auth.SignedContract, error) { return nil, stop(ctx) },
		func(*astral.Context) error { return refusal })
	if m != nil || !errors.Is(err, refusal) {
		t.Errorf("both = %v, %v; want the refusal of the answer", m, err)
	}
	finished(t, joinEnded, "the join")
}

func TestBothEndsTheAnswerWhenTheJoinFails(t *testing.T) {
	failure := errors.New("route not found")
	answerEnded := make(chan struct{})

	m, err := both(astral.NewContext(nil),
		func(*astral.Context) (*auth.SignedContract, error) { return nil, failure },
		stuck(answerEnded))
	if m != nil || !errors.Is(err, failure) {
		t.Errorf("both = %v, %v; want the failure of the join", m, err)
	}
	finished(t, answerEnded, "the answer")
}

func TestBothEndsTheAnswerWhenTheJoinEndsFirst(t *testing.T) {
	want := &auth.SignedContract{}
	answerEnded := make(chan struct{})
	stop := stuck(answerEnded)

	m, err := both(astral.NewContext(nil),
		func(*astral.Context) (*auth.SignedContract, error) { return want, nil },
		stop)
	if err != nil || m != want {
		t.Errorf("both = %v, %v; want the membership of the join", m, err)
	}
	finished(t, answerEnded, "the answer")
}

func TestBothEndsBothWhenTheContextEnds(t *testing.T) {
	ctx, cancel := astral.NewContext(nil).WithTimeout(20 * time.Millisecond)
	defer cancel()
	joinEnded, answerEnded := make(chan struct{}), make(chan struct{})
	stopJoin := stuck(joinEnded)

	m, err := both(ctx,
		func(ctx *astral.Context) (*auth.SignedContract, error) { return nil, stopJoin(ctx) },
		stuck(answerEnded))
	if m != nil || err == nil {
		t.Errorf("both = %v, %v; want the error of the ended join", m, err)
	}
	finished(t, joinEnded, "the join")
	finished(t, answerEnded, "the answer")
}

func TestOpenJoinPicksTheOpenRequestOfTheJoinerAtTheTier(t *testing.T) {
	joiner, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	request := func(who *astral.Identity, tier user.Tier) *user.SignedJoinRequest {
		return &user.SignedJoinRequest{JoinRequest: &user.JoinRequest{Joiner: who, Tier: tier}}
	}
	id := func(n byte) *astral.ObjectID { return &astral.ObjectID{Size: uint64(n)} }
	cases := []struct {
		name    string
		status  user.RequestStatus
		request astral.Object
		picked  bool
	}{
		{"open at the tier", user.RequestOpen, request(joiner, user.TierMember), true},
		{"other joiner", user.RequestOpen, request(other, user.TierMember), false},
		{"other tier", user.RequestOpen, request(joiner, user.TierTrusted), false},
		{"fulfilled", user.RequestFulfilled, request(joiner, user.TierMember), false},
		{"expired", user.RequestExpired, request(joiner, user.TierMember), false},
		{"nil request", user.RequestOpen, &user.SignedJoinRequest{}, false},
		{"another kind", user.RequestOpen, astral.NewString8("x"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := &openJoin{joiner: joiner, tier: user.TierMember}
			o.see(id(7), c.status, c.request)
			if got := o.id != nil; got != c.picked {
				t.Errorf("picked = %v; want %v", got, c.picked)
			}
		})
	}
}

func TestNotYetIsTheTextOfTheTwoRefusalsTheAnswerWaitsOut(t *testing.T) {
	for _, refusal := range []error{usermod.ErrNoJoinProposal, usermod.ErrJoinerNotSigned} {
		// why wrapped: a refusal crosses the query as its text alone.
		if !notYet(fmt.Errorf("remote: %v", refusal)) {
			t.Errorf("notYet(%q) = false; want true", refusal)
		}
	}
	for _, err := range []error{errors.New("not permitted"), errors.New("no power")} {
		if notYet(err) {
			t.Errorf("notYet(%q) = true; want false", err)
		}
	}
}
