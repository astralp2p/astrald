package swarmstate

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

func assertStatus(t *testing.T, set View, req *astral.ObjectID, now time.Time, want user.RequestStatus) {
	t.Helper()
	got, err := Status(set, req, now)
	if err != nil || got != want {
		t.Errorf("Status at %v = %q, %v; want %q", now, got, err, want)
	}
}

// TestStatusOpenFulfilledExpired checks each request kind against the result
// that answers it: open until the timeout, expired from the timeout on, and
// fulfilled once the set holds the result, after the timeout too.
func TestStatusOpenFulfilledExpired(t *testing.T) {
	x := newKey()
	tests := []struct {
		name    string
		request func(t *testing.T, f *awaitFixture) astral.Object
		result  func(t *testing.T, f *awaitFixture, req *astral.ObjectID) astral.Object
	}{
		{"ContractRequest",
			func(t *testing.T, f *awaitFixture) astral.Object {
				return requestOpenFor(t, f.m, x.id, user.RequestTimeout)
			},
			func(t *testing.T, f *awaitFixture, req *astral.ObjectID) astral.Object {
				return contractFor(t, f.m, x, otherAction, req)
			}},
		{"ExpelRequest",
			func(t *testing.T, f *awaitFixture) astral.Object { return expelRequest(t, f.m, x.id) },
			func(t *testing.T, f *awaitFixture, req *astral.ObjectID) astral.Object {
				return expulsionFor(t, f.u, x.id, req)
			}},
		{"JoinRequest",
			func(t *testing.T, f *awaitFixture) astral.Object { return joinRequest(t, f.m, x.id) },
			func(t *testing.T, f *awaitFixture, req *astral.ObjectID) astral.Object {
				return membershipFor(t, f.u, x, req)
			}},
		// note: the app's RelayFor contract names the filing host as subject.
		{"ApphostRegisterIdentityRequest",
			func(t *testing.T, f *awaitFixture) astral.Object { return registerRequest(t, f.m) },
			func(t *testing.T, f *awaitFixture, req *astral.ObjectID) astral.Object {
				return contractFor(t, x, f.m, relayForAction, req)
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAwaitFixture(t)
			obj := tt.request(t, f)
			req := f.add(t, obj)
			timeout := requestOf(req, obj).timeout

			assertStatus(t, f.s, req, timeout.Add(-time.Second), user.RequestOpen)
			assertStatus(t, f.s, req, timeout, user.RequestExpired)

			f.add(t, tt.result(t, f, req))
			assertStatus(t, f.s, req, timeout.Add(-time.Second), user.RequestFulfilled)
			assertStatus(t, f.s, req, timeout.Add(time.Hour), user.RequestFulfilled)
		})
	}
}

// TestStatusIgnoresExpelledAnswerers checks that answers never move the
// status: the Approval and the Decline of an expelled member, which admission
// keeps, leave the request open, and a Decline after the result leaves it
// fulfilled.
func TestStatusIgnoresExpelledAnswerers(t *testing.T) {
	f := newAwaitFixture(t)
	x := newKey()
	now := time.Now()
	f.add(t, membership(t, f.u, x), expulsion(t, f.u, x.id), approval(t, x, f.req), decline(t, x, f.req))
	assertStatus(t, f.s, f.req, now, user.RequestOpen)

	f.add(t, contractFor(t, f.m, f.app, otherAction, f.req), decline(t, f.u, f.req))
	assertStatus(t, f.s, f.req, now, user.RequestFulfilled)
}

// TestStatusRefusesNonRequest checks that an ID the set does not hold, and
// the ID of an entry that is not a request, have no status.
func TestStatusRefusesNonRequest(t *testing.T) {
	f := newAwaitFixture(t)
	answer := f.add(t, approval(t, f.u, f.req))
	unknown := mustID(t, contractRequest(t, f.m))
	for _, req := range []*astral.ObjectID{nil, unknown, answer} {
		if status, err := Status(f.s, req, time.Now()); !errors.Is(err, ErrNoRequest) {
			t.Errorf("Status(%v) = %q, %v; want %v", req, status, err, ErrNoRequest)
		}
	}
}
