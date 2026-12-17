package objects

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*objectsapi.ReadObjectAction](mod.isNode),
		authmod.Func[*objectsapi.SearchObjectAction](mod.isNode),
		authmod.Func[*objectsapi.ListRepositoriesAction](mod.isNode),
		authmod.NodeLocal(authmod.Func[*objectsapi.StoreObjectAction](mod.isNode)),
		authmod.NodeLocal(authmod.Func[*objectsapi.DeleteObjectAction](mod.isNode)),
		authmod.NodeLocal(authmod.Func[*objectsapi.ManageRepositoryAction](mod.isNode)),
		authmod.Func[*objectsapi.ReadBlueprintAction](mod.isNode),
		authmod.Func[*objectsapi.RegisterBlueprintAction](mod.isNode),
		authmod.Func[*objectsapi.RegisterDescriberAction](mod.isNode),
		authmod.Func[*objectsapi.RegisterFinderAction](mod.isNode),
		authmod.Func[*objectsapi.RegisterSearcherAction](mod.isNode),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
