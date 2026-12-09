package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// appRegistrationKind approves an app's registration under
// ApproveAppRegistrationAction with an Approval this node signs.
var appRegistrationKind = answerKind{
	action:  appRegistrationAction,
	approve: approveAppRegistration,
}

// appRegistrationAction returns the action actor needs to approve the app
// registration request id.
func appRegistrationAction(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject {
	return &user.ApproveAppRegistrationAction{Action: auth.NewAction(actor), RequestID: id}
}

// approveAppRegistration returns this node's Approval of the registration
// request id: the one the set holds, else a new one signed by the node key.
// It answers ErrNoPower when auth does not allow this node to approve id.
//
// why the node's power too: an Approval is checked against its issuer when it
// is read, and this node is the issuer whoever calls, so an Approval this node
// may not give would be stored and ignored.
// note: the user, too, gets "no power" on a Member host with
// register_self_approve off, and approves through a node that may approve.
func approveAppRegistration(mod *Module, ctx *astral.Context, id *astral.ObjectID, _ astral.Object) ([]astral.Object, error) {
	if !mod.Auth.Authorize(ctx, appRegistrationAction(mod.node.Identity(), id)) {
		return nil, usermod.ErrNoPower
	}
	a, err := mod.approval(ctx, id)
	if err != nil {
		return nil, err
	}
	return []astral.Object{a}, nil
}
