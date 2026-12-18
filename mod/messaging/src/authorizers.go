package messaging

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	messagingapi "github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*messagingapi.HostedMailboxRole](mod.isNode),
		authmod.Func[*messagingapi.SeeMailboxAction](mod.isNode),
		authmod.ByRole[*user.SwarmManagerRole, *messagingapi.SeeMailboxAction](),
		authmod.Func[*messagingapi.ManageMailboxAction](mod.isNode),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
