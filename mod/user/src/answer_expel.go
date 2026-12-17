package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// why no Approval: the Expulsion, which names the request, is both the answer and the result.
var expelKind = answerKind{
	action:  expelAction,
	approve: approveExpelRequest,
}

func expelAction(actor *astral.Identity, _ *astral.ObjectID, req astral.Object) auth.Authorizable {
	return &user.ExpelNodeAction{Check: auth.NewCheck(actor), SubjectID: req.(*user.SignedExpelRequest).Subject}
}

// approveExpelRequest returns the user's ban of the subject of req that names
// id as its RequestID, the one the set holds or a new one.
func approveExpelRequest(mod *Module, ctx *astral.Context, _ *astral.Identity, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
	subject := req.(*user.SignedExpelRequest).Subject
	if e := mod.expulsionAnswering(id, subject); e != nil {
		return []astral.Object{e}, nil
	}

	e, err := mod.signExpulsion(ctx, subject, id)
	if err != nil {
		return nil, err
	}
	return []astral.Object{e}, nil
}

// note: the ban of a user.expel names no request, and ObjectID.IsEqual reads its receiver.
func (mod *Module) expulsionAnswering(id *astral.ObjectID, subject *astral.Identity) (found *user.SignedExpulsion) {
	mod.swarmState.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		e, ok := obj.(*user.SignedExpulsion)
		if ok && !e.IsNil() && e.RequestID != nil && e.RequestID.IsEqual(id) && e.Subject.IsEqual(subject) {
			found = e
		}
		return found == nil
	})
	return
}
