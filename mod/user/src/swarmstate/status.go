package swarmstate

import (
	"time"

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

	switch {
	case fulfilled:
		return user.RequestFulfilled, nil
	case !now.Before(r.timeout):
		// note: Await expires at the same instant.
		return user.RequestExpired, nil
	}
	return user.RequestOpen, nil
}
