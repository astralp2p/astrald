package auth

import (
	"time"

	"github.com/astralp2p/astral-go/astral"
)

// clauseValidity is the validity of a contract that answers a request of an app, before the issuer's own expiry bounds it.
const clauseValidity = 10 * 365 * 24 * time.Hour

// ClauseExpiry returns filedAt, the FiledAt of the request, plus clauseValidity, but no later than issuerExpiry; a zero
// issuerExpiry sets no bound.
// Each link of a request passes its own expiry to the next, so no link outlives its parent.
func ClauseExpiry(filedAt, issuerExpiry astral.Time) astral.Time {
	expires := filedAt.Time().Add(clauseValidity)
	if bound := issuerExpiry.Time(); !bound.IsZero() && bound.Before(expires) {
		expires = bound
	}
	return astral.Time(expires)
}
