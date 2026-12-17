package apphost

import (
	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// seeAppRequestsAuthorizer returns the handler of AuthorizeSeeAppRequests.
//
// why NodeLocal: the clause answers for the app acting as itself, never for
// the issuer of a contract that carries SeeSwarm.
func (mod *Module) seeAppRequestsAuthorizer() authmod.TypedHandler {
	return authmod.NodeLocal(authmod.Func[*user.SeeSwarmAction](mod.AuthorizeSeeAppRequests))
}

// AuthorizeSeeAppRequests allows an app to see one entry of SwarmState: an
// AppRequest it filed or is the subject of, an Approval or Decline of such a
// request whose issuer is the swarm's user or may manage the swarm now, or a
// contract whose issuer or subject is the app. It allows nothing for the swarm
// as a whole.
//
// why the walk for an answer's issuer: the power to answer is checked when an
// app reads the answer, not when the swarm admits it, so an issuer that lost
// ManageSwarmAction, or was expelled, stops being seen (the auth walk's veto
// refuses an expelled node).
func (mod *Module) AuthorizeSeeAppRequests(ctx *astral.Context, a *user.SeeSwarmAction) bool {
	if a.EntryID == nil {
		return false
	}
	obj, ok := mod.User.SwarmGet(a.EntryID)
	if !ok {
		return false
	}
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

// concernsApp reports whether req was filed by app or names it as subject.
func concernsApp(req *apphost.SignedAppRequest, app *astral.Identity) bool {
	return !req.IsNil() && (req.FiledBy.IsEqual(app) || req.Subject.IsEqual(app))
}

// answerConcernsApp reports whether an answer by issuer to the request id is
// one app may see: the request concerns app, and issuer is the swarm's user
// or may manage the swarm.
func (mod *Module) answerConcernsApp(ctx *astral.Context, id *astral.ObjectID, issuer, app *astral.Identity) bool {
	if id == nil {
		return false
	}
	obj, ok := mod.User.SwarmGet(id)
	req, _ := obj.(*apphost.SignedAppRequest)
	return ok && concernsApp(req, app) &&
		(issuer.IsEqual(mod.User.Identity()) || mod.Auth.Authorize(ctx, &user.ManageSwarmAction{Action: authapi.NewAction(issuer)}))
}
