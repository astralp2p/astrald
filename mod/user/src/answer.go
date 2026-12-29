package user

import (
	"fmt"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// AnswerAs answers the request with the entry ID id as signer; see
// usermod.Module.
//
// note: an expired request is one whose Timeout has passed at the call,
// whatever its status, since nodes cannot tell when an answer was signed.
// why a request filed in the future is refused: a result can last from the
// FiledAt of its request, as a membership does for a year, so a filer that
// dates its request ahead would extend it.
func (mod *Module) AnswerAs(ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, approve bool) ([]astral.Object, error) {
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
	var action authapi.Authorizable
	switch {
	case !ok:
		return nil, usermod.ErrNotAnswerable
	case !approve && kind.Decline != nil:
		action = kind.Decline(signer, id)
	default:
		action = kind.Action(signer, id)
	}
	switch {
	case !mod.Auth.Authorize(ctx, action):
		return nil, usermod.ErrNoPower
	case approve && kind.Approve != nil:
		return kind.Approve(ctx, signer, id, req)
	}
	return mod.answerOf(ctx, signer, id, approve)
}

// answerOf returns signer's answer to the request id, an Approval when approve
// is true and a Decline otherwise: the one the set holds, else a new one
// signed by the key of signer.
//
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the same answer is a second entry.
func (mod *Module) answerOf(ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, approve bool) ([]astral.Object, error) {
	var body crypto.SignableTextObject
	if approve {
		if a := approvalOf(mod.swarmState, signer, id); a != nil {
			return []astral.Object{a}, nil
		}
		body = userapi.NewApproval(signer, id)
	} else {
		if d := declineOf(mod.swarmState, signer, id); d != nil {
			return []astral.Object{d}, nil
		}
		body = userapi.NewDecline(signer, id)
	}

	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(signer), body)
	if err != nil {
		return nil, fmt.Errorf("sign the answer: %w", err)
	}
	if a, ok := body.(*userapi.Approval); ok {
		return []astral.Object{&userapi.SignedApproval{Approval: a, IssuerSig: sig}}, nil
	}
	return []astral.Object{&userapi.SignedDecline{Decline: body.(*userapi.Decline), IssuerSig: sig}}, nil
}

// declineOf returns the Decline of the request id by issuer that v holds, or
// nil.
func declineOf(v swarmstate.View, issuer *astral.Identity, id *astral.ObjectID) *userapi.SignedDecline {
	return findEntry(v, func(d *userapi.SignedDecline) bool {
		return !d.IsNil() && d.Issuer.IsEqual(issuer) && d.RequestID != nil && d.RequestID.IsEqual(id)
	})
}

// approvalOf returns the Approval of the request id by issuer that v holds,
// or nil.
func approvalOf(v swarmstate.View, issuer *astral.Identity, id *astral.ObjectID) *userapi.SignedApproval {
	return findEntry(v, func(a *userapi.SignedApproval) bool {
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
