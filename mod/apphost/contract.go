package apphost

import (
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// NewHostedAppContract creates the hosted_app contract a host issues an
// identity it mints: Issuer node, Subject app, a HostedAppAction permit with
// Delegation 0, then permits. The host of app is the contract's Issuer.
//
// why: the contract is part of registration, and nothing withholds it; a
// swarm sibling reaches an app only through it (decided 2026-11-06).
func NewHostedAppContract(node, app *astral.Identity, duration time.Duration, permits ...*auth.Permit) *auth.Contract {
	return &auth.Contract{
		Issuer:    node,
		Subject:   app,
		Permits:   append([]*auth.Permit{{Action: astral.String8(apphost.HostedAppAction{}.ObjectType())}}, permits...),
		ExpiresAt: astral.Time(time.Now().Add(duration)),
	}
}
