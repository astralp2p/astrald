package apphost

import (
	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// appRegistrationAction returns the action actor needs to approve the app
// registration request id.
func appRegistrationAction(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject {
	return &apphostapi.ApproveAppRegistrationAction{Action: auth.NewAction(actor), RequestID: id}
}

// approveAppRegistration returns the Approval of the registration request id
// signed by the key as names, this node's or the user's: the one the set
// holds, else a new one. It answers ErrNoPower when auth does not allow the
// signer to approve id.
//
// why the signer's power too: an Approval is checked against its issuer when
// it is read, and the signer is the issuer whoever calls, so an Approval the
// signer may not give would be stored and ignored.
// note: with the node key, the user, too, gets "no power" on a Member host
// with register_self_approve off; the user approves there with as=user.
func (mod *Module) approveAppRegistration(ctx *astral.Context, as usermod.AnswerSigner, id *astral.ObjectID, _ astral.Object) ([]astral.Object, error) {
	signer := mod.node.Identity()
	if as == usermod.AnswerAsUser {
		signer = mod.User.Identity()
	}
	if signer.IsZero() || !mod.Auth.Authorize(ctx, appRegistrationAction(signer, id)) {
		return nil, usermod.ErrNoPower
	}
	a, err := mod.User.Approval(ctx, as, id)
	if err != nil {
		return nil, err
	}
	return []astral.Object{a}, nil
}
