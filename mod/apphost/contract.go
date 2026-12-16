package apphost

import (
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// NewHostedAppContract returns the contract by which node hosts app: a
// HostedAppAction permit, then permits.
func NewHostedAppContract(node, app *astral.Identity, duration time.Duration, permits ...*auth.Permit) *auth.Contract {
	return &auth.Contract{
		Issuer:    node,
		Subject:   app,
		Permits:   append([]*auth.Permit{{Action: astral.String8(apphost.HostedAppAction{}.ObjectType())}}, permits...),
		ExpiresAt: astral.Time(time.Now().Add(duration)),
	}
}
