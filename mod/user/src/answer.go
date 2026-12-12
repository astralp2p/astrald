package user

import (
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// AnswerAs answers the request with the entry ID id for actor; see
// usermod.Module.
//
// note: an expired request is one whose Timeout has passed at the call,
// whatever its status, since nodes cannot tell when an answer was signed.
// why a request filed in the future is refused: a result can last from the
// FiledAt of its request, as a membership does for a year, so a filer that
// dates its request ahead would extend it.
func (mod *Module) AnswerAs(ctx *astral.Context, actor *astral.Identity, id *astral.ObjectID, approve bool) ([]astral.Object, error) {
	req, _ := mod.swarmState.Get(id)
	filedAt, timeout, ok := mod.swarmState.Window(req)
	now := time.Now()
	switch {
	case !ok:
		return nil, swarmstate.ErrNoRequest
	case !now.Before(timeout):
		return nil, usermod.ErrRequestExpired
	case now.Before(filedAt):
		return nil, usermod.ErrRequestFromFuture
	}

	kind, ok := mod.kinds.answers[req.ObjectType()]
	switch {
	case !ok:
		return nil, usermod.ErrNotAnswerable
	case !mod.Auth.Authorize(ctx, kind.Action(actor, id)):
		return nil, usermod.ErrNoPower
	case !approve:
		return mod.decline(ctx, id)
	}
	return kind.Approve(ctx, id, req)
}

// decline returns this node's Decline of the request id: the one the set
// holds, else a new one signed by the node key.
//
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the same Decline is a second entry.
func (mod *Module) decline(ctx *astral.Context, id *astral.ObjectID) ([]astral.Object, error) {
	node := mod.node.Identity()
	if d := declineOf(mod.swarmState, node, id); d != nil {
		return []astral.Object{d}, nil
	}

	d := user.NewDecline(node, id)
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(node), d)
	if err != nil {
		return nil, fmt.Errorf("sign the decline: %w", err)
	}
	return []astral.Object{&user.SignedDecline{Decline: d, IssuerSig: sig}}, nil
}

// NodeApproval returns this node's Approval of the request id: the one the
// set holds, else a new one signed by the node key; see usermod.Module.
//
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the same Approval is a second entry.
func (mod *Module) NodeApproval(ctx *astral.Context, id *astral.ObjectID) (*user.SignedApproval, error) {
	node := mod.node.Identity()
	if a := approvalOf(mod.swarmState, node, id); a != nil {
		return a, nil
	}

	a := user.NewApproval(node, id)
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(node), a)
	if err != nil {
		return nil, fmt.Errorf("sign the approval: %w", err)
	}
	return &user.SignedApproval{Approval: a, IssuerSig: sig}, nil
}

// declineOf returns the Decline of the request id by issuer that v holds, or
// nil.
func declineOf(v swarmstate.View, issuer *astral.Identity, id *astral.ObjectID) *user.SignedDecline {
	return findEntry(v, func(d *user.SignedDecline) bool {
		return !d.IsNil() && d.Issuer.IsEqual(issuer) && d.RequestID != nil && d.RequestID.IsEqual(id)
	})
}

// approvalOf returns the Approval of the request id by issuer that v holds,
// or nil.
func approvalOf(v swarmstate.View, issuer *astral.Identity, id *astral.ObjectID) *user.SignedApproval {
	return findEntry(v, func(a *user.SignedApproval) bool {
		return !a.IsNil() && a.Issuer.IsEqual(issuer) && a.RequestID != nil && a.RequestID.IsEqual(id)
	})
}

// findEntry returns the first entry of type T in v that match accepts, or
// the zero T.
//
// note: an entry may come from the network with any field nil, a RequestID
// included, so match checks every pointer it reads.
func findEntry[T astral.Object](v swarmstate.View, match func(T) bool) (found T) {
	v.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		e, ok := obj.(T)
		if ok && match(e) {
			found = e
			return false
		}
		return true
	})
	return found
}
