package user

import (
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// answerAuthorizers returns the handlers of the answer actions this module
// registers: the contract request clause, the two user-only clauses and the
// caller's clause of user.answer_request. mod/apphost registers the clauses of
// the app registration, and mod/sys the manager's.
//
// why one list: the tests register the same handlers on a real auth module,
// so a change here reaches them.
func (mod *Module) answerAuthorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*user.ApproveContractRequestAction](mod.AuthorizeApproveContractRequest),
		authmod.Func[*user.ApproveJoinAction](mod.AuthorizeApproveJoin),
		authmod.Func[*user.ApproveExpelAction](mod.AuthorizeApproveExpel),
		authmod.NodeLocal(authmod.Func[*user.AnswerRequestAction](mod.AuthorizeAnswerRequest)),
	}
}

// AuthorizeAnswerRequest allows this node and the swarm user to call
// user.answer_request on a query that originates on this node.
//
// why local queries only: an answer is signed with the keys this node holds,
// the user key included, so a caller on another node answers through its own.
// IsLocalQuery refuses an MCP query too.
// why NodeLocal: the right to call belongs to the caller as itself, and no
// contract chain carries it.
// note: a local query with no caller is this node's (core/router.go), so it
// passes.
func (mod *Module) AuthorizeAnswerRequest(ctx *astral.Context, a *user.AnswerRequestAction) bool {
	return authmod.IsLocalQuery(ctx) && mod.authorizeUserOrNode(a.Actor())
}
