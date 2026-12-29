package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// answerKind is how AnswerAs approves one kind of the module's own requests.
type answerKind struct {
	action func(signer *astral.Identity, id *astral.ObjectID, req astral.Object) auth.Authorizable
	// decline is the action a decline asks; nil asks action.
	decline func(signer *astral.Identity, id *astral.ObjectID) auth.Authorizable
	// note: approve adds no entry, and returns those of an earlier approval when the set holds them.
	approve func(mod *Module, ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, req astral.Object) ([]astral.Object, error)
}

func (k answerKind) bind(mod *Module) usermod.AnswerKind {
	approve := k.approve
	return usermod.AnswerKind{
		Action: func(signer *astral.Identity, id *astral.ObjectID) auth.Authorizable {
			req, _ := mod.swarmState.Get(id)
			return k.action(signer, id, req)
		},
		Decline: k.decline,
		Approve: func(ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
			return approve(mod, ctx, signer, id, req)
		},
	}
}

var ownAnswerKinds = map[string]answerKind{
	userapi.SignedJoinRequest{}.ObjectType():     joinKind,
	userapi.SignedExpelRequest{}.ObjectType():    expelKind,
	userapi.SignedContractRequest{}.ObjectType(): contractRequestKind,
}
