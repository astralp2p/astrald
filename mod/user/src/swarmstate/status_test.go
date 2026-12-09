package swarmstate

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// assertStatus checks that Status and EachRequest both give req the status
// want at now.
func assertStatus(t *testing.T, set View, req *astral.ObjectID, now time.Time, want user.RequestStatus) {
	t.Helper()
	got, err := Status(set, req, now)
	if err != nil || got != want {
		t.Errorf("Status at %v = %q, %v; want %q", now, got, err, want)
	}

	var listed []user.RequestStatus
	EachRequest(set, now, func(id *astral.ObjectID, status user.RequestStatus, _ astral.Object) bool {
		if *id == *req {
			listed = append(listed, status)
		}
		return true
	})
	if len(listed) != 1 || listed[0] != want {
		t.Errorf("EachRequest at %v lists %q; want [%q]", now, listed, want)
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

// TestStatusNamesRequestSubject checks that only the result Await returns
// fulfils a request: the approver's link to the filing host, and an expulsion
// that names a contract request, leave it open.
func TestStatusNamesRequestSubject(t *testing.T) {
	f := newAwaitFixture(t)
	now := time.Now()
	f.add(t, contractFor(t, f.u, f.m, otherAction, f.req), expulsionFor(t, f.u, f.app.id, f.req))
	assertStatus(t, f.s, f.req, now, user.RequestOpen)

	f.add(t, contractFor(t, f.m, f.app, otherAction, f.req))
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

// TestEachRequestListsRequestsInOrder checks that EachRequest passes fn only
// the requests, in insertion order, each with its stored entry, and stops
// when fn returns false.
func TestEachRequestListsRequestsInOrder(t *testing.T) {
	f := newAwaitFixture(t)
	f.add(t, approval(t, f.u, f.req))
	expel := f.add(t, expelRequest(t, f.m, newKey().id))
	f.add(t, contractFor(t, f.m, f.app, otherAction, f.req))

	var ids []*astral.ObjectID
	EachRequest(f.s, time.Now(), func(id *astral.ObjectID, _ user.RequestStatus, obj astral.Object) bool {
		if stored, _ := f.s.Get(id); stored != obj {
			t.Errorf("EachRequest passed %v for %v; want the stored entry", obj, id)
		}
		ids = append(ids, id)
		return true
	})
	if len(ids) != 2 || *ids[0] != *f.req || *ids[1] != *expel {
		t.Errorf("EachRequest listed %v; want [%v %v]", ids, f.req, expel)
	}

	calls := 0
	EachRequest(f.s, time.Now(), func(*astral.ObjectID, user.RequestStatus, astral.Object) bool {
		calls++
		return false
	})
	if calls != 1 {
		t.Errorf("EachRequest called fn %d times after it returned false; want 1", calls)
	}
}
