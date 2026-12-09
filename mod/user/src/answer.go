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
func (mod *Module) AnswerAs(ctx *astral.Context, actor *astral.Identity, id *astral.ObjectID, approve bool) ([]astral.Object, error) {
	req, _ := mod.swarmState.Get(id)
	timeout, ok := swarmstate.Timeout(req)
	switch {
	case !ok:
		return nil, swarmstate.ErrNoRequest
	case !time.Now().Before(timeout):
		return nil, usermod.ErrRequestExpired
	case !approve:
		return mod.decline(ctx, id)
	}

	kind, ok := answerKinds[req.ObjectType()]
	switch {
	case !ok:
		return nil, usermod.ErrNotAnswerable
	case !mod.Auth.Authorize(ctx, kind.action(actor, id)):
		return nil, usermod.ErrNoPower
	}
	return kind.approve(mod, ctx, id, req)
}

// decline returns this node's Decline of the request id: the one the set
// holds, else a new one signed by the node key.
//
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the same Decline is a second entry.
func (mod *Module) decline(ctx *astral.Context, id *astral.ObjectID) ([]astral.Object, error) {
	node := mod.node.Identity()
	if d := mod.declineOf(node, id); d != nil {
		return []astral.Object{d}, nil
	}

	d := user.NewDecline(node, id)
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(node), d)
	if err != nil {
		return nil, fmt.Errorf("sign the decline: %w", err)
	}
	return []astral.Object{&user.SignedDecline{Decline: d, IssuerSig: sig}}, nil
}

// declineOf returns the Decline of the request id by issuer that the set
// holds, or nil.
func (mod *Module) declineOf(issuer *astral.Identity, id *astral.ObjectID) (found *user.SignedDecline) {
	mod.swarmState.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		d, ok := obj.(*user.SignedDecline)
		if ok && !d.IsNil() && d.Issuer.IsEqual(issuer) && d.RequestID.IsEqual(id) {
			found = d
		}
		return found == nil
	})
	return
}
