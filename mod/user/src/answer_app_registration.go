package user

import (
	"fmt"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// appRegistrationKind approves an app's registration under
// ApproveAppRegistrationAction with an Approval this node signs.
var appRegistrationKind = answerKind{
	action: func(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject {
		return &user.ApproveAppRegistrationAction{Action: auth.NewAction(actor), RequestID: id}
	},
	approve: approveAppRegistration,
}

// approveAppRegistration returns this node's Approval of the registration
// request id: the one the set holds, else a new one signed by the node key.
//
// why an Approval only: the host mints the app once it reads an Approval
// whose issuer auth allows to approve the request.
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the same Approval is a second entry.
func approveAppRegistration(mod *Module, ctx *astral.Context, id *astral.ObjectID, _ astral.Object) ([]astral.Object, error) {
	node := mod.node.Identity()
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
