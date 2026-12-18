package auth

import (
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// ClauseValidity is the validity of a contract that answers a contract request, before the issuer's own expiry bounds it.
const ClauseValidity = 10 * 365 * 24 * time.Hour

// ClauseExpiry returns req.FiledAt plus validity, but no later than issuerExpiry; a zero issuerExpiry sets no bound.
// Each link of a request passes its own expiry to the next, so no link outlives its parent.
func ClauseExpiry(req *user.ContractRequest, validity time.Duration, issuerExpiry astral.Time) astral.Time {
	if req == nil {
		return astral.Time{}
	}
	expires := req.FiledAt.Time().Add(validity)
	if bound := issuerExpiry.Time(); !bound.IsZero() && bound.Before(expires) {
		expires = bound
	}
	return astral.Time(expires)
}
