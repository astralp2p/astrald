package user

import (
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// answerAuthorizers returns the handlers of the answer actions this module
// registers: the app registration and contract request clauses and the two
// user-only clauses.
//
// why one list: the tests register the same handlers on a real auth module,
// so a change here reaches them.
func (mod *Module) answerAuthorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*user.ApproveAppRegistrationAction](mod.AuthorizeApproveAppRegistration),
		authmod.Func[*user.ApproveContractRequestAction](mod.AuthorizeApproveContractRequest),
		authmod.Func[*user.ApproveJoinAction](mod.AuthorizeApproveJoin),
		authmod.Func[*user.ApproveExpelAction](mod.AuthorizeApproveExpel),
	}
}

// AuthorizeApproveAppRegistration allows the user and every Privileged node to
// approve an app's registration. mod/apphost adds the hosting node while its
// register_self_approve is on.
//
// why Privileged and not Member or Trusted: any Privileged node may accept a
// registration (operator, 2026-12-08).
// why the clause answers at every hop: the user and a Privileged node head
// contract chains (authorizers ticket, operator 2026-12-08), so either may
// extend the right with a contract that names the action.
// note: an expelled node has no tier, and the ban veto refuses it first.
func (mod *Module) AuthorizeApproveAppRegistration(_ *astral.Context, a *user.ApproveAppRegistrationAction) bool {
	return mod.authorizeUser(a.Actor()) || mod.AtLeast(a.Actor(), user.TierPrivilegedMember)
}
