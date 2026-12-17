package apphost

import (
	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*apphost.HostedIdentityRole](mod.isNode),
		authmod.ByRole[*user.SwarmMemberRole, *apphost.HostedIdentityRole](),
		authmod.ByRole[*apphost.HostedIdentityRole, *apphost.RegisterHandlerAction](),
		// todo: unwrap in wave 5; until wave 4's allow-list, a node link must not carry these four to its subject.
		authmod.NodeLocal(authmod.Func[*apphost.ManageHandlerAction](mod.isNode)),
		authmod.NodeLocal(authmod.Func[*apphost.CancelQueryAction](mod.isNode)),
		authmod.NodeLocal(authmod.Func[*apphost.ManageTokenAction](mod.isNode)),
		authmod.NodeLocal(authmod.Func[*apphost.HoldObjectAction](mod.isNode)),
		// todo: wave 5 decides who holds objects once StoreObjectsAction is deleted.
		authmod.NodeLocal(authmod.Func[*apphost.HoldObjectAction](mod.storesObjects)),
		authmod.ByRole[*user.SwarmManagerRole, *apphost.ApproveAppRegistrationAction](),
		authmod.NodeLocal(authmod.Func[*apphost.ApproveAppRegistrationAction](mod.selfApproves)),
		authmod.ByRole[*apphost.HostedIdentityRole, *objects.ReadBlueprintAction](),
		authmod.ByRole[*apphost.HostedIdentityRole, *objects.RegisterBlueprintAction](),
		authmod.NodeLocal(authmod.Func[*user.SeeSwarmAction](mod.seesAppEntry)),
		// todo: delete once objects asks ReadBlueprintAction and RegisterBlueprintAction.
		authmod.NodeLocal(authmod.Func[*authapi.UseBlueprintsAction](mod.isHostedHere)),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}

func (mod *Module) storesObjects(ctx *astral.Context, a *apphost.HoldObjectAction) bool {
	return mod.Auth.Authorize(ctx, &authapi.StoreObjectsAction{Action: authapi.NewAction(a.Actor())})
}

func (mod *Module) isHostedHere(ctx *astral.Context, a authapi.Authorizable) bool {
	contracts, err := mod.Auth.SignedContracts().
		WithIssuer(mod.node.Identity()).
		WithSubject(a.Actor()).
		WithAction(&apphost.HostedIdentityRole{}).
		Find(ctx.ExcludeZone(astral.ZoneNetwork))
	return err == nil && len(contracts) > 0
}

// why the filer: every member holds every request, so the switch alone would approve the registrations of other hosts.
func (mod *Module) selfApproves(ctx *astral.Context, a *apphost.ApproveAppRegistrationAction) bool {
	switch {
	case !mod.config.RegisterSelfApprove || !mod.isNode(ctx, a):
		return false
	case a.RequestID == nil:
		return mod.unclaimed()
	case mod.User == nil:
		return false
	}
	entry, _ := mod.User.SwarmGet(a.RequestID)
	req, ok := entry.(*apphost.SignedRegisterIdentityRequest)
	return ok && !req.IsNil() && req.FiledBy.IsEqual(mod.node.Identity())
}

// why: an app follows its own requests, their answers and its contracts (user.follow_swarm_state).
func (mod *Module) seesAppEntry(ctx *astral.Context, a *user.SeeSwarmAction) bool {
	if a.EntryID == nil || mod.User == nil {
		return false
	}
	obj, _ := mod.User.SwarmGet(a.EntryID)
	switch e := obj.(type) {
	case *apphost.SignedAppRequest:
		return concernsApp(e, a.Actor())
	case *user.SignedApproval:
		return !e.IsNil() && mod.answerConcernsApp(ctx, e.RequestID, e.Issuer, a.Actor())
	case *user.SignedDecline:
		return !e.IsNil() && mod.answerConcernsApp(ctx, e.RequestID, e.Issuer, a.Actor())
	case *authapi.SignedContract:
		return !e.IsNil() && (e.Issuer.IsEqual(a.Actor()) || e.Subject.IsEqual(a.Actor()))
	}
	return false
}

func concernsApp(req *apphost.SignedAppRequest, app *astral.Identity) bool {
	return !req.IsNil() && (req.FiledBy.IsEqual(app) || req.Subject.IsEqual(app))
}

// why the role at read time: an answer of an issuer that lost the manager role, or was expelled, stops being seen.
func (mod *Module) answerConcernsApp(ctx *astral.Context, id *astral.ObjectID, issuer, app *astral.Identity) bool {
	if id == nil {
		return false
	}
	obj, _ := mod.User.SwarmGet(id)
	req, ok := obj.(*apphost.SignedAppRequest)
	return ok && concernsApp(req, app) &&
		(issuer.IsEqual(mod.User.Identity()) || mod.Auth.Authorize(ctx, &user.SwarmManagerRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(issuer)}}))
}
