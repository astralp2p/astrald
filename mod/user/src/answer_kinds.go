package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// answerKind is how AnswerAs approves one kind of request.
type answerKind struct {
	// action returns the answer action actor needs to approve the request id.
	action func(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject
	// approve returns the entries that carry this node's approval of the
	// request id, stored as req, the approval first. It adds none of them,
	// and returns the entries of an earlier approval when the set holds them.
	//
	// note: AnswerAs has checked the action for the actor, so approve checks
	// only the power its entries need, such as their issuer's.
	approve func(mod *Module, ctx *astral.Context, id *astral.ObjectID, req astral.Object) ([]astral.Object, error)
}

// answerKinds maps the object type of a stored signed request to its kind. A
// request of a type the map does not hold may be declined, never approved.
//
// why one map: each kind adds one entry here and its approve function in a
// file of its own.
var answerKinds = map[string]answerKind{
	user.SignedApphostRegisterIdentityRequest{}.ObjectType(): appRegistrationKind,
	user.SignedJoinRequest{}.ObjectType():                    joinKind,
	user.SignedExpelRequest{}.ObjectType():                   expelKind,
	user.SignedContractRequest{}.ObjectType():                contractRequestKind,
}
