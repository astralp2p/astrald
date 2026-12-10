package swarmstate

import (
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// Status returns the status of the request req in set at now: fulfilled when
// set holds a result of the request, the entry Await returns, else expired
// once the request's Timeout has passed, else open. It returns ErrNoRequest
// when set holds no request with the ID req.
//
// why derived from set: the status is information only, so no entry stores
// it and every node that holds the same set reads the same status.
// note: answers never move the status. An Approval or a Decline of any
// issuer, an expelled member included, leaves it as it is, and a result
// counts without an Approval and after a Decline.
// note: the call reads the whole set once.
func Status(set View, req *astral.ObjectID, now time.Time) (user.RequestStatus, error) {
	obj, _ := set.Get(req)
	r := requestOf(req, obj)
	if r == nil {
		return "", ErrNoRequest
	}

	fulfilled := false
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		fulfilled = r.isResult(obj)
		return !fulfilled
	})
	return r.status(fulfilled, now), nil
}

// EachRequest calls fn for every request in set, in insertion order, with
// its Status at now and the stored request, until fn returns false. It skips
// every entry that is not a request.
//
// note: the call reads the set twice, whatever the number of requests. A
// result added between the two reads leaves its request unfulfilled.
func EachRequest(set View, now time.Time, fn func(id *astral.ObjectID, status user.RequestStatus, obj astral.Object) bool) {
	results := resultsByRequest(set)
	set.Each(func(id *astral.ObjectID, obj astral.Object) bool {
		r := requestOf(id, obj)
		if r == nil {
			return true
		}
		return fn(id, r.status(slices.ContainsFunc(results[*id], r.isResult), now), obj)
	})
}

// Window returns the FiledAt and the Timeout of the request obj, and false
// when obj is not a request.
func Window(obj astral.Object) (filedAt, timeout time.Time, ok bool) {
	r := requestOf(nil, obj)
	if r == nil {
		return time.Time{}, time.Time{}, false
	}
	return r.filedAt, r.timeout, true
}

// status returns the status of r at now, given whether the set holds its
// result.
func (r *request) status(fulfilled bool, now time.Time) user.RequestStatus {
	switch {
	case fulfilled:
		return user.RequestFulfilled
	case !now.Before(r.timeout):
		// note: Await expires at the same instant.
		return user.RequestExpired
	}
	return user.RequestOpen
}

// resultsByRequest returns the contracts and expulsions in set by the
// RequestID they name.
func resultsByRequest(set View) map[astral.ObjectID][]astral.Object {
	results := map[astral.ObjectID][]astral.Object{}
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		if id := requestIDOf(obj); id != nil {
			results[*id] = append(results[*id], obj)
		}
		return true
	})
	return results
}

// requestIDOf returns the RequestID a contract or an expulsion names, or nil.
func requestIDOf(obj astral.Object) *astral.ObjectID {
	switch e := obj.(type) {
	case *auth.SignedContract:
		if !e.IsNil() {
			return e.RequestID
		}
	case *user.SignedExpulsion:
		if !e.IsNil() {
			return e.RequestID
		}
	}
	return nil
}
