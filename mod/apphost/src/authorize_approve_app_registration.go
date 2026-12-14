package apphost

import (
	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// approveAppRegistrationAuthorizer returns the hosting node's clause of
// ApproveAppRegistrationAction as auth registers it.
//
// why NodeLocal: register_self_approve is a setting of this node that no other
// node reads, so the host never hands its self-approval on by signing a
// contract that names the action.
func (mod *Module) approveAppRegistrationAuthorizer() authmod.TypedHandler {
	return authmod.NodeLocal(authmod.Func[*apphostapi.ApproveAppRegistrationAction](mod.AuthorizeApproveAppRegistration))
}

// AuthorizeApproveAppRegistration allows this node to approve a registration
// it filed, for an app it hosts, while register_self_approve is on. On an
// unclaimed node, the registration names no request.
// AuthorizeUserApproveAppRegistration allows the user and every
// ManageSwarmAction holder.
//
// why the filer is read: every member holds every request, so without it a
// node with the switch on would approve the registrations of other hosts.
// why no request on an unclaimed node: its SwarmState admits none, so
// apphost.register files none (selfApprovedApp).
func (mod *Module) AuthorizeApproveAppRegistration(_ *astral.Context, a *apphostapi.ApproveAppRegistrationAction) bool {
	self := mod.node.Identity()
	switch {
	case !mod.config.RegisterSelfApprove || !a.Actor().IsEqual(self):
		return false
	case a.RequestID == nil:
		return mod.unclaimed()
	case mod.User == nil:
		return false
	}
	entry, _ := mod.User.SwarmGet(a.RequestID)
	req, ok := entry.(*apphostapi.SignedRegisterIdentityRequest)
	return ok && !req.IsNil() && req.FiledBy.IsEqual(self)
}

// userApproveAppRegistrationAuthorizer returns the clause of
// ApproveAppRegistrationAction that allows the user and every
// ManageSwarmAction holder, as auth registers it.
//
// why not NodeLocal: the user and a ManageSwarmAction holder head contract
// chains (authorizers ticket, operator 2026-12-08), so either may extend the
// right with a contract that names the action.
func (mod *Module) userApproveAppRegistrationAuthorizer() authmod.TypedHandler {
	return authmod.Func[*apphostapi.ApproveAppRegistrationAction](mod.AuthorizeUserApproveAppRegistration)
}

// AuthorizeUserApproveAppRegistration allows the user and every
// ManageSwarmAction holder to approve an app's registration. A node without
// the user module allows nobody.
//
// why ManageSwarmAction: any Privileged node could accept a registration
// (operator, 2026-12-08), and ManageSwarmAction carries every power of that
// row (operator, 2026-12-14). A Member and a ManageUserDataAction holder are
// refused.
// note: an expelled node holds nothing (Holds), and the ban veto refuses it
// first.
func (mod *Module) AuthorizeUserApproveAppRegistration(_ *astral.Context, a *apphostapi.ApproveAppRegistrationAction) bool {
	actor := a.Actor()
	switch {
	case mod.User == nil || actor.IsZero():
		return false
	case actor.IsEqual(mod.User.Identity()):
		return true
	}
	return mod.User.Holds(actor, manageSwarmAction)
}
