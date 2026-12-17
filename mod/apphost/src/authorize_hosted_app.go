package apphost

import (
	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// addAuthorizers registers the hosting handlers with the auth module.
//
// why NodeLocal: hosting is a place on this node, given to the app it hosts.
// The handlers answer for that app as the caller, never as a contract's
// issuer, so the app cannot sign either action on to another identity.
// note: registration signs no permit for either action, so these handlers are
// the only way an app holds them on its host.
func (mod *Module) addAuthorizers() {
	mod.Auth.Add(
		authmod.NodeLocal(authmod.Func[*authapi.ServeAppsAction](mod.AuthorizeServeApps)),
		authmod.NodeLocal(authmod.Func[*authapi.UseBlueprintsAction](mod.AuthorizeUseBlueprints)),
	)
}

// AuthorizeServeApps allows an app this node hosts to host on this node:
// install its own handler and advertise its own services.
func (mod *Module) AuthorizeServeApps(ctx *astral.Context, a *authapi.ServeAppsAction) bool {
	return mod.isHostedApp(ctx, a.Actor())
}

// AuthorizeUseBlueprints allows an app this node hosts to read and register
// this node's blueprints.
//
// why: a registered app syncs the blueprints of its types
// (apps.WithBlueprintSync), so hosting it means serving them.
func (mod *Module) AuthorizeUseBlueprints(ctx *astral.Context, a *authapi.UseBlueprintsAction) bool {
	return mod.isHostedApp(ctx, a.Actor())
}

// isHostedApp reports whether actor is hosted on this node: the subject of an
// active hosted_app contract that this node issued.
//
// note: a messaging participant holds the same contract, so it is hosted too.
func (mod *Module) isHostedApp(ctx *astral.Context, actor *astral.Identity) bool {
	// why: a lookup with a zero subject drops its subject filter.
	if actor.IsZero() {
		return false
	}

	contracts, err := mod.Auth.SignedContracts().
		WithIssuer(mod.node.Identity()).
		WithSubject(actor).
		WithAction(&apphost.HostedAppAction{}).
		Find(ctx.ExcludeZone(astral.ZoneNetwork))
	if err != nil {
		// why: a lookup fault must not read as hosting.
		mod.log.Errorv(1, "error finding the hosted_app contract of %v: %v", actor, err)
		return false
	}
	return len(contracts) > 0
}
