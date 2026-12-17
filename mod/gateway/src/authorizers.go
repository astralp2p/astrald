package gateway

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*authapi.UseGatewayAction](mod.isGatewayEnabled),
	}
}

// why: the ops test the switch first, because Authorize goes on to contracts and external authorities after a false handler.
func (mod *Module) isGatewayEnabled(*astral.Context, authapi.Authorizable) bool {
	return mod.config.Gateway.Enabled
}
