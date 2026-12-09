package apphost

import (
	"github.com/astralp2p/astral-go/api/user"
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
	return authmod.NodeLocal(authmod.Func[*user.ApproveAppRegistrationAction](mod.AuthorizeApproveAppRegistration))
}

// AuthorizeApproveAppRegistration allows this node to approve a registration
// it filed, for an app it hosts, while register_self_approve is on. mod/user
// allows the user and every Privileged node.
//
// why the filer is read: every member holds every request, so without it a
// node with the switch on would approve the registrations of other hosts.
func (mod *Module) AuthorizeApproveAppRegistration(_ *astral.Context, a *user.ApproveAppRegistrationAction) bool {
	self := mod.node.Identity()
	if !mod.config.RegisterSelfApprove || !a.Actor().IsEqual(self) || mod.User == nil {
		return false
	}
	entry, _ := mod.User.SwarmGet(a.RequestID)
	req, ok := entry.(*user.SignedApphostRegisterIdentityRequest)
	return ok && !req.IsNil() && req.FiledBy.IsEqual(self)
}
