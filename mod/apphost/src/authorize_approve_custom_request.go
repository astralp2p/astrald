package apphost

import (
	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// approveCustomRequestAuthorizer returns the user's clause of
// ApproveCustomRequestAction as auth registers it.
//
// why not NodeLocal: the user heads contract chains, so the user may pass the
// permit on with a contract that names the action. The answer is still signed
// with the user key, which user.answer_request lets only the user, the
// appointed manager on a query from this node, and a caller that may sign
// with the user key choose (c7_asuser_gate), so such a holder answers only
// when it may also sign as the user.
func (mod *Module) approveCustomRequestAuthorizer() authmod.TypedHandler {
	return authmod.Func[*apphostapi.ApproveCustomRequestAction](mod.AuthorizeApproveCustomRequest)
}

// holderApproveCustomRequestAuthorizer returns the clause of
// ApproveCustomRequestAction that allows a ManageSwarmAction holder, as auth
// registers it.
//
// why NodeLocal: a holder answers a request of level manage_swarm as itself,
// with its node key, and passes the permit on to nobody.
func (mod *Module) holderApproveCustomRequestAuthorizer() authmod.TypedHandler {
	return authmod.NodeLocal(authmod.Func[*apphostapi.ApproveCustomRequestAction](mod.AuthorizeHolderApproveCustomRequest))
}

// AuthorizeApproveCustomRequest allows the user to answer an app request of
// either level that SwarmState holds.
// AuthorizeHolderApproveCustomRequest allows a ManageSwarmAction holder to
// answer an app request of level manage_swarm that SwarmState holds. A node
// without the user module allows nobody.
//
// why the request is read: its Approver, which the host signed, decides who
// may answer, so a request the set lacks allows nothing.
// note: an expelled node holds nothing (Holds), and the ban veto refuses it
// first.
func (mod *Module) AuthorizeApproveCustomRequest(_ *astral.Context, a *apphostapi.ApproveCustomRequestAction) bool {
	req := mod.customRequest(a.RequestID)
	actor := a.Actor()
	return req != nil && !actor.IsZero() && actor.IsEqual(mod.User.Identity())
}

func (mod *Module) AuthorizeHolderApproveCustomRequest(_ *astral.Context, a *apphostapi.ApproveCustomRequestAction) bool {
	req := mod.customRequest(a.RequestID)
	actor := a.Actor()
	return req != nil && req.Approver == apphostapi.ApproverManageSwarm &&
		!actor.IsZero() && mod.User.Holds(actor, manageSwarmAction)
}

// customRequest returns the app request with the entry ID id that SwarmState
// holds, or nil, also on a node without the user module.
func (mod *Module) customRequest(id *astral.ObjectID) *apphostapi.CustomRequest {
	if mod.User == nil || id == nil {
		return nil
	}
	entry, _ := mod.User.SwarmGet(id)
	r, _ := entry.(*apphostapi.SignedCustomRequest)
	if r.IsNil() {
		return nil
	}
	return r.CustomRequest
}
