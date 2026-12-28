package user

import (
	"slices"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opInfoArgs struct {
	Out string
}

// OpInfo returns the node's state and manager, and on a claimed node the
// identity and contract metadata of the active contract.
//
// A fresh or unclaimed node answers State and Manager to every caller the
// apphost gate admits. A claimed node answers a caller authorized for
// user.SeeSwarmAction and an app hosted in its swarm (isHostedInSwarm), and
// auth.ErrNotPermitted to any other.
//
// why an app without SeeSwarmAction: it reads which app manages a sibling and
// whose node it is; the action would also open the roster and SwarmState to it.
//
// why no check before the claim: State and Manager are what a setup client
// reads to choose its next step, and neither names a user.
func (mod *Module) OpInfo(ctx *astral.Context, q *routing.IncomingQuery, args opInfoArgs) (err error) {
	ch := q.Accept(channel.WithOutputFormat(args.Out))
	defer ch.Close()

	info := &user.Info{
		State:   astral.String8(mod.Sys.NodeState(ctx)),
		Manager: mod.Sys.Manager(),
	}

	ac := mod.ActiveContract()
	if ac == nil {
		return ch.Send(info)
	}

	if !mod.Auth.Authorize(ctx, &user.SeeSwarmAction{Check: auth.NewCheck(q.Caller())}) && !mod.isHostedInSwarm(ctx, q.Caller()) {
		return ch.Send(auth.ErrNotPermitted)
	}

	info.NodeAlias = astral.String8(mod.Dir.DisplayName(ac.Subject))
	info.UserAlias = astral.String8(mod.Dir.DisplayName(mod.Identity()))
	info.ContractID, _ = astral.ResolveObjectID(ac)
	info.Contract = ac
	return ch.Send(info)
}

// isHostedInSwarm reports whether a current member of the local swarm, of any
// role, hosts app: a contract in force that the member issued gives app
// HostedIdentityRole. An app the user expelled is not hosted.
//
// why not swarmstate.IsHostedApp: it counts a host after its expulsion and a
// contract after its expiry.
func (mod *Module) isHostedInSwarm(ctx *astral.Context, app *astral.Identity) bool {
	if app.IsZero() || mod.isBanned(app) {
		return false
	}
	contracts, err := mod.Auth.SignedContracts().
		WithSubject(app).
		WithAction(&apphost.HostedIdentityRole{}).
		Find(ctx.ExcludeZone(astral.ZoneNetwork))
	if err != nil {
		mod.log.Error("find the hosts of %v: %v", app, err)
		return false
	}
	return slices.ContainsFunc(contracts, func(sc *auth.SignedContract) bool {
		return mod.IsSwarmMember(sc.Issuer)
	})
}
