package apphost

import (
	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/indexing"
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
		authmod.Func[*apphost.ManageHandlerAction](mod.isNode),
		authmod.Func[*apphost.CancelQueryAction](mod.isNode),
		authmod.Func[*apphost.ManageTokenAction](mod.isNode),
		authmod.Func[*apphost.HoldObjectAction](mod.isNode),
		authmod.ByRole[*user.SwarmManagerRole, *apphost.ApproveAppRegistrationAction](),
		authmod.Func[*apphost.ApproveAppRegistrationAction](mod.selfApproves),
		authmod.ByRole[*apphost.HostedIdentityRole, *objects.ReadBlueprintAction](),
		authmod.ByRole[*apphost.HostedIdentityRole, *objects.RegisterBlueprintAction](),
		authmod.ByRole[*apphost.HostedIdentityRole, *objects.RegisterDescriberAction](),
		authmod.ByRole[*apphost.HostedIdentityRole, *objects.RegisterFinderAction](),
		authmod.ByRole[*apphost.HostedIdentityRole, *objects.RegisterSearcherAction](),
		authmod.ByRole[*apphost.HostedIdentityRole, *indexing.RegisterIndexerAction](),
		authmod.ByRole[*apphost.HostedIdentityRole, *authapi.AskAuthorizationAction](),
		authmod.ByRole[*user.SwarmManagerRole, *apphost.AppGroupMemberRole](),
		authmod.Func[*apphost.AppGroupMemberRole](mod.createdGroup),
		authmod.Func[*user.SeeSwarmAction](mod.seesAppEntry),
	}
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}

// why the filer: every member holds every request, so the switch alone would approve the registrations of other hosts.
func (mod *Module) selfApproves(ctx *astral.Context, a *apphost.ApproveAppRegistrationAction) bool {
	switch {
	case !mod.config.RegisterAutoApprove || !mod.isNode(ctx, a):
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

// why: an app follows its own requests, their answers and its contracts (user.follow_swarmstate).
func (mod *Module) seesAppEntry(ctx *astral.Context, a *user.SeeSwarmAction) bool {
	if a.EntryID == nil || mod.User == nil {
		return false
	}
	obj, _ := mod.User.SwarmGet(a.EntryID)
	switch e := obj.(type) {
	case *apphost.SignedAppRequest, *apphost.SignedAppGroupJoinRequest:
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

func concernsApp(req astral.Object, app *astral.Identity) bool {
	switch r := req.(type) {
	case *apphost.SignedAppRequest:
		return !r.IsNil() && (r.FiledBy.IsEqual(app) || r.Subject.IsEqual(app))
	case *apphost.SignedAppGroupJoinRequest:
		return !r.IsNil() && r.FiledBy.IsEqual(app)
	}
	return false
}

// why the role at read time: an answer of an issuer that lost the manager role, or was expelled, stops being seen.
func (mod *Module) answerConcernsApp(ctx *astral.Context, id *astral.ObjectID, issuer, app *astral.Identity) bool {
	if id == nil {
		return false
	}
	req, _ := mod.User.SwarmGet(id)
	return concernsApp(req, app) &&
		(issuer.IsEqual(mod.User.Identity()) || mod.Auth.Authorize(ctx, &user.SwarmManagerRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(issuer)}}))
}
