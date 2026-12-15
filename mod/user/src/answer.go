package user

import (
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// AnswerAs answers the request with the entry ID id for actor, with the key
// as names; see usermod.Module.
//
// note: an expired request is one whose Timeout has passed at the call,
// whatever its status, since nodes cannot tell when an answer was signed.
// why a request filed in the future is refused: a result can last from the
// FiledAt of its request, as a membership does for a year, so a filer that
// dates its request ahead would extend it.
// why a decline keeps the node key by default: a Decline of this node ends
// its auto-answer rules, so the node key's decline is the answer of today
// for every kind (c7_default).
// why the gate of the user key after the kind action: the kind action says
// who may answer, and the gate says who may choose the user key
// (c7_asuser_gate).
// why the gate reads the resolved signer: an absent as chooses the user key
// for a join, an expulsion and a user-level app request (c7_default), and
// only the three callers of mayAnswerAsUser choose it, explicitly or by
// default (user.answer_request, Signers). Any other holder of the kind action
// gets "no power" there (a ManageSwarm holder's expel: pending operator
// decision).
func (mod *Module) AnswerAs(ctx *astral.Context, actor *astral.Identity, id *astral.ObjectID, approve bool, as usermod.AnswerSigner) ([]astral.Object, error) {
	if !as.Valid() {
		return nil, usermod.ErrInvalidSigner
	}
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
	}
	natural := kind.Signer(req)
	if !approve {
		natural = usermod.AnswerAsNode
	}
	if as == usermod.AnswerAsDefault {
		as = natural
	}
	switch {
	case as == usermod.AnswerAsNode && natural == usermod.AnswerAsUser:
		return nil, usermod.ErrNoPower
	case as == usermod.AnswerAsUser && !mod.mayAnswerAsUser(ctx, actor):
		return nil, usermod.ErrNoPower
	case !approve:
		return mod.decline(ctx, as, id)
	}
	return kind.Approve(ctx, as, id, req)
}

// mayAnswerAsUser reports whether actor may ask this node for the user key's
// signature on an answer: the user, the appointed manager on a query from
// this node, or a caller that crypto lets sign with the user key, such as
// one a sudo contract of the user names (c7_asuser_gate).
//
// why not this node: a local caller carrying no identity is promoted to it
// (core/router.go), and crypto refuses the node key's own caller a signer.
func (mod *Module) mayAnswerAsUser(ctx *astral.Context, actor *astral.Identity) bool {
	switch {
	case mod.authorizeUser(actor):
		return true
	case authmod.IsLocalQuery(ctx) && mod.isManager(actor):
		return true
	case mod.Identity() == nil || actor.IsZero():
		return false
	}
	return mod.Crypto.AuthorizeSigner(ctx, actor, secp256k1.FromIdentity(mod.Identity())) == nil
}

// signerID returns the identity whose key as names: this node for
// AnswerAsDefault and AnswerAsNode, the user for AnswerAsUser, or
// user.ErrNoActiveContract on an unclaimed node.
func (mod *Module) signerID(as usermod.AnswerSigner) (*astral.Identity, error) {
	if as != usermod.AnswerAsUser {
		return mod.node.Identity(), nil
	}
	if id := mod.Identity(); id != nil {
		return id, nil
	}
	return nil, user.ErrNoActiveContract
}

// decline returns the Decline of the request id signed by the key as names:
// the one the set holds, else a new one.
//
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the same Decline is a second entry.
func (mod *Module) decline(ctx *astral.Context, as usermod.AnswerSigner, id *astral.ObjectID) ([]astral.Object, error) {
	signer, err := mod.signerID(as)
	if err != nil {
		return nil, err
	}
	if d := declineOf(mod.swarmState, signer, id); d != nil {
		return []astral.Object{d}, nil
	}

	d := user.NewDecline(signer, id)
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(signer), d)
	if err != nil {
		return nil, fmt.Errorf("sign the decline: %w", err)
	}
	return []astral.Object{&user.SignedDecline{Decline: d, IssuerSig: sig}}, nil
}

// Approval returns the Approval of the request id signed by the key as
// names: the one the set holds, else a new one; see usermod.Module.
//
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the same Approval is a second entry.
func (mod *Module) Approval(ctx *astral.Context, as usermod.AnswerSigner, id *astral.ObjectID) (*user.SignedApproval, error) {
	signer, err := mod.signerID(as)
	if err != nil {
		return nil, err
	}
	if a := approvalOf(mod.swarmState, signer, id); a != nil {
		return a, nil
	}

	a := user.NewApproval(signer, id)
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(signer), a)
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
