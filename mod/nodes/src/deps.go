package nodes

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/mod/dir"
	"github.com/astralp2p/astrald/mod/events"
	"github.com/astralp2p/astrald/mod/exonet"
	ipmod "github.com/astralp2p/astrald/mod/ip"
	"github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/scheduler"
)

type Deps struct {
	Auth      auth.Module
	Crypto    crypto.Module
	Dir       dir.Module
	User      swarmView
	Exonet    exonet.Module
	Objects   objects.Module
	Scheduler scheduler.Module
	Events    events.Module
}

// swarmView is the part of the user module this module reads: who the user is,
// who is in the local swarm, who ever held a Membership in it, and how to hand
// an object to the siblings.
//
// why declared here and not mod/user's Module: this module calls five of its
// methods, so its tests answer them with closures. core.Inject matches the
// "user" module by field name and assignability, so the narrow interface
// injects as well.
type swarmView interface {
	Identity() *astral.Identity
	LocalSwarm() []*astral.Identity
	IsSwarmMember(id *astral.Identity) bool
	HeldMembership(id *astral.Identity) bool
	PushToSiblings(ctx *astral.Context, obj astral.Object)
}

// LoadDependencies injects deps and registers the "linked" directory filter
// and the wake of relayed queries on a new contract.
//
// note: the root rule of a relay, the hosted_app contract's issuer, is
// apphost's (AuthorizeHostedAppIssuer).
func (mod *Module) LoadDependencies(*astral.Context) (err error) {
	err = core.Inject(mod.node, &mod.Deps)
	if err != nil {
		return
	}

	// why optional: a node without the ip module (no tcp or kcp) still links,
	// and core.Inject fails on a missing module.
	mod.subnets, _ = core.Load[subnetLister](mod.node, ipmod.ModuleName)
	mod.fingerprints, _ = core.Load[fingerprinter](mod.node, ipmod.ModuleName)

	mod.Dir.SetFilter("linked", func(identity *astral.Identity) bool {
		return mod.IsLinked(identity)
	})

	mod.Auth.OnContractIndexed(mod.onContractIndexed)

	return err
}
