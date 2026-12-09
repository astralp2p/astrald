package user

import (
	"fmt"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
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
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the same Approval is a second entry.
// note: the user, too, gets "no power" on a Member host with
// register_self_approve off, and approves through a node that may approve.
func approveAppRegistration(mod *Module, ctx *astral.Context, id *astral.ObjectID, _ astral.Object) ([]astral.Object, error) {
	node := mod.node.Identity()
	if !mod.Auth.Authorize(ctx, appRegistrationAction(node, id)) {
		return nil, usermod.ErrNoPower
	}
	if a := mod.approvalOf(node, id); a != nil {
		return []astral.Object{a}, nil
	}

	a := user.NewApproval(node, id)
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(node), a)
	if err != nil {
		return nil, fmt.Errorf("sign the approval: %w", err)
	}
	return []astral.Object{&user.SignedApproval{Approval: a, IssuerSig: sig}}, nil
}

// approvalOf returns the Approval of the request id by issuer that the set
// holds, or nil.
func (mod *Module) approvalOf(issuer *astral.Identity, id *astral.ObjectID) (found *user.SignedApproval) {
	mod.swarmState.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		a, ok := obj.(*user.SignedApproval)
		if ok && !a.IsNil() && a.Issuer.IsEqual(issuer) && a.RequestID.IsEqual(id) {
			found = a
		}
		return found == nil
	})
	return
}
