package user

import (
	"github.com/astralp2p/astral-go/api/user"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// answerAuthorizers returns the handlers of the answer actions this module
// registers: the contract request clause and the two user-only clauses.
// mod/apphost registers the clauses of the app registration.
//
// why one list: the tests register the same handlers on a real auth module,
// so a change here reaches them.
func (mod *Module) answerAuthorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*user.ApproveContractRequestAction](mod.AuthorizeApproveContractRequest),
		authmod.Func[*user.ApproveJoinAction](mod.AuthorizeApproveJoin),
		authmod.Func[*user.ApproveExpelAction](mod.AuthorizeApproveExpel),
	}
}
