package swarmstate

import (
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// admitExpulsion admits a signed expulsion that the swarm's user issued.
//
// why: the user is fixed for the swarm, so an expulsion of another issuer is
// never anchored.
// why the user's own expulsion is refused: Expelled would report the user,
// and readers would skip every entry the user signs; Expel refuses it too.
func admitExpulsion(swarmUser *astral.Identity, e *user.SignedExpulsion) Verdict {
	if e.IsNil() || e.Subject.IsZero() || e.Subject.IsEqual(swarmUser) || !e.Issuer.IsEqual(swarmUser) {
		return Reject
	}
	return Accept
}
