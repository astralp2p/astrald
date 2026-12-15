package apphost

import (
	"fmt"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// closeCustomRequest is the custom_request reactor: once an open app request this
// node filed holds an answer whose issuer may answer it now, it returns this
// node's result that closes the request with that answer. It acts on the
// first such answer in insertion order, an Approval or a Decline: at level
// user only the user's, at level manage_swarm one that auth allows the
// issuer.
//
// why the issuer is authorized at read: admission anchors an answer on any
// member, so without the check any member would answer another member's app.
// An answer auth refuses stays in the set as a trace and is not acted on.
// why the user's identity at level user and not auth: admission accepts a
// user-level result only on the user's answer, so the host reads the same
// rule.
// why a Decline ends the request too: the app hears the decline, unlike the
// requester of any other kind (child 5 design).
// why an expired request is left: an answer that reaches the host after the
// Timeout gets no result, and the app hears expired.
// why the stored result ends the rule: this node looks for its own result
// before it signs, so a later pass and a pass after a restart write none.
// note: the reactor context carries no query origin, so the appointed
// manager's answer clause never counts here.
func (mod *Module) closeCustomRequest(ctx *astral.Context, v usermod.SwarmView, req *apphostapi.SignedCustomRequest) ([]astral.Object, error) {
	self := mod.node.Identity()
	// why the timeout before Expelled: Expelled scans the set, and an expired
	// request stays in it.
	if req.IsNil() || !req.FiledBy.IsEqual(self) || !time.Now().Before(req.Timeout.Time()) || v.Expelled(req.FiledBy) {
		return nil, nil
	}
	id, err := astral.ResolveObjectID(req)
	if err != nil {
		return nil, err
	}
	if hasCustomResult(v, id, self) {
		return nil, nil
	}
	answerID, verdict := mod.actedAnswer(ctx, v, req.CustomRequest, id)
	if answerID == nil {
		return nil, nil
	}

	body := &apphostapi.CustomRequestResult{Host: self, RequestID: id, AnswerID: answerID, Verdict: verdict}
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(self), body)
	if err != nil {
		return nil, fmt.Errorf("sign the result of app request %v: %w", id, err)
	}
	return []astral.Object{&apphostapi.SignedCustomRequestResult{CustomRequestResult: body, HostSig: sig}}, nil
}

// actedAnswer returns the entry ID of the first answer to the app request id,
// stored as req, whose issuer is not expelled and may answer it now, and the
// verdict it gives; or nil.
func (mod *Module) actedAnswer(ctx *astral.Context, v usermod.SwarmView, req *apphostapi.CustomRequest, id *astral.ObjectID) (answerID *astral.ObjectID, verdict apphostapi.CustomVerdict) {
	v.Each(func(eid *astral.ObjectID, obj astral.Object) bool {
		var issuer *astral.Identity
		var named *astral.ObjectID
		switch a := obj.(type) {
		case *user.SignedApproval:
			if a.IsNil() {
				return true
			}
			issuer, named, verdict = a.Issuer, a.RequestID, apphostapi.CustomApproved
		case *user.SignedDecline:
			if a.IsNil() {
				return true
			}
			issuer, named, verdict = a.Issuer, a.RequestID, apphostapi.CustomDeclined
		default:
			return true
		}
		if named == nil || !named.IsEqual(id) || issuer.IsZero() || v.Expelled(issuer) || !mod.mayAnswer(ctx, req, issuer, id) {
			return true
		}
		answerID = eid
		return false
	})
	return answerID, verdict
}

// mayAnswer reports whether issuer may answer the app request id, stored as
// req, now: the user at level user, and whoever auth allows
// ApproveCustomRequestAction at level manage_swarm.
func (mod *Module) mayAnswer(ctx *astral.Context, req *apphostapi.CustomRequest, issuer *astral.Identity, id *astral.ObjectID) bool {
	if req.Approver == apphostapi.ApproverUser {
		return issuer.IsEqual(mod.User.Identity())
	}
	return mod.Auth.Authorize(ctx, customRequestAction(issuer, id))
}

// hasCustomResult reports whether v holds host's result of the app request
// id.
func hasCustomResult(v usermod.SwarmView, id *astral.ObjectID, host *astral.Identity) bool {
	return holds(v, func(r *apphostapi.SignedCustomRequestResult) bool {
		return !r.IsNil() && r.RequestID != nil && r.RequestID.IsEqual(id) && r.Host.IsEqual(host)
	})
}
