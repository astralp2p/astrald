package services

import (
	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/user"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.ByRole[*apphost.HostedIdentityRole, *services.AdvertiseServiceAction](),
		authmod.ByRole[*user.SwarmManagerRole, *services.DiscoverServiceAction](),
	}
}
