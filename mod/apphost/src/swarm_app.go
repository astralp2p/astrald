package apphost

import (
	"slices"

	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
)

// IsSwarmApp reports whether app is hosted on a node of the local swarm. A
// host is the subject of an active relay-for contract the app issued, the same
// lookup OpHosts answers.
//
// why: a contract is indexed only when issuer and subject both signed it, so
// only a swarm node can be the subject of an app's contract naming it.
// why a host of any tier: this is the app's standing, not its host's, and the
// tier matrix narrows only what a node may do as itself (authorizers ticket).
// todo: read the host's tier. An app hosted on a Member still sees a sibling's
// open offerings when it asks that sibling directly.
func (mod *Module) IsSwarmApp(ctx *astral.Context, app *astral.Identity) bool {
	if app == nil || app.IsZero() || mod.User == nil {
		return false
	}
	swarm := mod.User.LocalSwarm()
	if len(swarm) == 0 {
		return false
	}
	contracts, err := mod.Auth.SignedContracts().
		WithIssuer(app).
		WithAction(&nodes.RelayForAction{}).
		Find(ctx.ExcludeZone(astral.ZoneNetwork))
	if err != nil {
		// why: a lookup fault must not read as membership.
		mod.log.Errorv(1, "error finding hosts of %v: %v", app, err)
		return false
	}
	for _, c := range contracts {
		if c.Subject != nil && slices.ContainsFunc(swarm, c.Subject.IsEqual) {
			return true
		}
	}
	return false
}

// isAppHost reports whether host counts as a host of an app for this node. A
// claimed node counts only current members of its local swarm, so an expelled
// or lapsed former member is no host. An unclaimed node counts every host.
// Spec: .ai/system/topics/app-routing.md, Resolving the host.
//
// why: a former member's relay contract stays indexed after it leaves, and
// the reach of an app is its host's swarm.
//
// why: claimed is read from the user identity and not from an empty swarm, so
// a swarm lookup fault on a claimed node never reads as no filter.
// why a host of any tier: reaching an app on a sibling is connectivity, which a
// Member keeps (authorizers matrix); the app and its host still authorize what
// the caller does there.
func (mod *Module) isAppHost(host *astral.Identity) bool {
	if mod.User == nil || mod.User.Identity() == nil {
		return true
	}
	return mod.User.IsSwarmMember(host)
}
