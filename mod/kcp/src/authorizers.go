package kcp

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/kcp"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.ByRole[*user.SwarmMemberRole, *kcp.ManageEndpointPortAction](),

		authmod.Func[*kcp.SeeEndpointPortsAction](mod.isNode),
		authmod.ByRole[*user.SwarmManagerRole, *kcp.SeeEndpointPortsAction](),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
