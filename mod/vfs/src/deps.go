package vfs

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) LoadDependencies(*astral.Context) (err error) {
	if err = core.Inject(mod.node, &mod.Deps); err != nil {
		return
	}

	// note: the module runs without the user module.
	core.Inject(mod.node, &mod.OptionalDeps)

	// todo: delete once mod/apphost asks objects.ReadObjectAction.
	mod.Auth.Add(authmod.NodeLocal(authmod.Func[*authapi.SeeObjectsAction](mod.AuthorizeSeeObjects)))

	return
}
