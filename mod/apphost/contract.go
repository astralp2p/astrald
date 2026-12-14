package apphost

import (
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// NewHostedAppContract creates the contract by which node attests that it
// hosts app: Issuer node, Subject app, one hosted_app permit, Delegation 0,
// no constraints, valid for duration (child 10).
//
// why: the hosted_app contract is part of registration, and nothing withholds
// it; a swarm sibling reaches an app only through it (decided 2026-11-06).
// Spec: .ai/system/protocols/apphost/types/mod.apphost.hosted_app_action.md
func NewHostedAppContract(node, app *astral.Identity, duration time.Duration) *auth.Contract {
	return &auth.Contract{
		Issuer:    node,
		Subject:   app,
		Permits:   []*auth.Permit{{Action: astral.String8(apphost.HostedAppAction{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(duration)),
	}
}

// IsHostedAppContract reports whether c is exactly that shape: one hosted_app
// permit with Delegation 0 and no constraints.
//
// note: it reads no party; the caller checks the parties it expects.
func IsHostedAppContract(c *auth.Contract) bool {
	if c == nil || len(c.Permits) != 1 || c.Permits[0] == nil {
		return false
	}
	p := c.Permits[0]
	return string(p.Action) == apphost.HostedAppAction{}.ObjectType() && p.Delegation == 0 &&
		(p.Constraints == nil || len(p.Constraints.Objects()) == 0)
}
