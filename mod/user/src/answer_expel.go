package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// expelKind approves an expel request under ApproveExpelAction with the
// Expulsion the user key signs.
//
// why no Approval: the Expulsion, which names the request, is both the answer
// and the result, and an Approval would ask the user key for a second
// signature that grants nothing.
// why the action decides who answers: its handler allows the user and every
// ManageSwarmAction holder other than this node (AuthorizeApproveExpel), and a
// contract the user signs hands the right on. The Expulsion is signed with the
// user key either way (a ManageSwarm holder's expel: pending operator
// decision).
//
// why the user key by default: the user signs every Expulsion, so as=node
// approves nothing (c7_default).
var expelKind = answerKind{
	action:  expelAction,
	signer:  usermod.AnswerAsUser,
	approve: approveExpelRequest,
}

// expelAction returns the action actor needs to approve the expel request id.
func expelAction(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject {
	return &user.ApproveExpelAction{Action: auth.NewAction(actor), RequestID: id}
}

// approveExpelRequest returns the user's ban of the subject of the expel
// request req, whose entry ID is id, that names id as its RequestID: the one
// the set holds, else a new one the user key signs.
//
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the same ban is a second entry.
// note: the hook of the added ban pushes it to the subject from every node
// linked with it; unlike user.expel, this node dials no subject it is not
// linked with.
// note: AnswerAs calls it with as=user alone (c7_default), and the user key
// signs.
func approveExpelRequest(mod *Module, ctx *astral.Context, _ usermod.AnswerSigner, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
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

// expulsionAnswering returns the ban of subject that names the request id as
// its RequestID and that the set holds, or nil.
//
// note: the ban of a user.expel names no request, and ObjectID.IsEqual reads
// its receiver, so the nil check comes first.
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
