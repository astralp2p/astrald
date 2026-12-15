package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// answerKind is how AnswerAs approves one kind of the module's own requests.
type answerKind struct {
	// action returns the answer action actor needs to answer the request id.
	action func(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject
	// signer is the key an approval is signed with when the caller names none
	// (c7_default).
	signer usermod.AnswerSigner
	// approve returns the entries that carry the approval of the request id,
	// stored as req, signed with the key as names, the approval first. It
	// adds none of them, and returns the entries of an earlier approval when
	// the set holds them.
	//
	// note: AnswerAs has checked the action for the actor and the gate of
	// as, so approve checks only the power its entries need, such as their
	// signer's.
	approve func(mod *Module, ctx *astral.Context, as usermod.AnswerSigner, id *astral.ObjectID, req astral.Object) ([]astral.Object, error)
}

// bind returns k as the answer kind of mod.
func (k answerKind) bind(mod *Module) usermod.AnswerKind {
	approve, signer := k.approve, k.signer
	return usermod.AnswerKind{
		Action: k.action,
		Signer: func(astral.Object) usermod.AnswerSigner { return signer },
		Approve: func(ctx *astral.Context, as usermod.AnswerSigner, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
			return approve(mod, ctx, as, id, req)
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
	user.SignedJoinRequest{}.ObjectType():     joinKind,
	user.SignedExpelRequest{}.ObjectType():    expelKind,
	user.SignedContractRequest{}.ObjectType(): contractRequestKind,
}
