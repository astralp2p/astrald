package apphost

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// addAuthorizers registers the hosting handlers with the auth module.
//
// why NodeLocal: hosting is a place on this node, given to the app it hosts.
// The handlers answer for that app as the caller, never as a contract's
// issuer, so the app cannot sign either action on to another identity.
// note: the node→app contract that apphost.register signs still carries both
// actions (withHostingPermits), so these handlers add a path and remove none.
func (mod *Module) addAuthorizers() {
	mod.Auth.Add(
		authmod.NodeLocal(authmod.Func[*auth.ServeAppsAction](mod.AuthorizeServeApps)),
		authmod.NodeLocal(authmod.Func[*auth.UseBlueprintsAction](mod.AuthorizeUseBlueprints)),
	)
}

// AuthorizeServeApps allows an app this node hosts to host on this node:
// install its own handler and advertise its own services.
func (mod *Module) AuthorizeServeApps(ctx *astral.Context, a *auth.ServeAppsAction) bool {
	return mod.isHostedApp(ctx, a.Actor())
}

// AuthorizeUseBlueprints allows an app this node hosts to read and register
// this node's blueprints.
//
// why: a registered app syncs the blueprints of its types
// (apps.WithBlueprintSync), so hosting it means serving them.
func (mod *Module) AuthorizeUseBlueprints(ctx *astral.Context, a *auth.UseBlueprintsAction) bool {
	return mod.isHostedApp(ctx, a.Actor())
}

// isHostedApp reports whether actor is hosted on this node: the issuer of an
// active relay-for contract whose subject is this node.
//
// why the relay contract: every registration signs it, whatever the register
// policy decides, and only this node signs as its subject.
// note: a messaging participant holds the same contract, so it is hosted too.
func (mod *Module) isHostedApp(ctx *astral.Context, actor *astral.Identity) bool {
	// why: a lookup with a zero issuer drops its issuer filter.
	if actor.IsZero() {
		return false
	}

	contracts, err := mod.Auth.SignedContracts().
		WithIssuer(actor).
		WithSubject(mod.node.Identity()).
		WithAction(&nodes.RelayForAction{}).
		Find(ctx.ExcludeZone(astral.ZoneNetwork))
	if err != nil {
		// why: a lookup fault must not read as hosting.
		mod.log.Errorv(1, "error finding the relay contract of %v: %v", actor, err)
		return false
	}
	return len(contracts) > 0
}
