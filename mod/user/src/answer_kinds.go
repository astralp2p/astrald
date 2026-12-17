package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// answerKind is how AnswerAs approves one kind of the module's own requests.
type answerKind struct {
	// action returns the action signer needs to approve the request id, stored as req.
	action func(signer *astral.Identity, id *astral.ObjectID, req astral.Object) auth.Authorizable
	// approve returns the entries that carry signer's approval of the request
	// id, stored as req, the approval first. It adds none of them, and returns
	// the entries of an earlier approval when the set holds them.
	//
	// note: AnswerAs has checked the action for signer, so approve checks only
	// the power its entries need, such as their issuer's.
	approve func(mod *Module, ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, req astral.Object) ([]astral.Object, error)
}

// bind returns k as the answer kind of mod.
func (k answerKind) bind(mod *Module) usermod.AnswerKind {
	approve := k.approve
	return usermod.AnswerKind{
		Action: func(signer *astral.Identity, id *astral.ObjectID) auth.ActionObject {
			req, _ := mod.swarmState.Get(id)
			return k.action(signer, id, req)
		},
		Approve: func(ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
			return approve(mod, ctx, signer, id, req)
		},
	}
}

// ownAnswerKinds maps the object type of each of the module's own signed
// requests to its kind. The kind table adds the answer kinds of the
// SwarmKindProviders (newSwarmKinds).
//
// why one map: each kind adds one entry here and its approve function in a
// file of its own.
var ownAnswerKinds = map[string]answerKind{
	userapi.SignedJoinRequest{}.ObjectType():     joinKind,
	userapi.SignedExpelRequest{}.ObjectType():    expelKind,
	userapi.SignedContractRequest{}.ObjectType(): contractRequestKind,
}
