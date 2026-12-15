package apphost

import (
	"errors"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// autoAnswer is the AutoAnswer reactor: it approves, as this node, an open app
// registration whose filer is not expelled and that this node has not
// answered, through AnswerAs. Auth decides whether this node may: a refusal
// writes nothing.
//
// why no check of its own: power comes only from the handlers of
// ApproveAppRegistrationAction, so register_self_approve decides the host's
// approval of its own app, and ManageSwarmAction decides a holder's.
// why a request filed in the future writes nothing and reports no error: it
// is early, not wrong, and the reactor loop passes again at its FiledAt.
// why any answer of this node ends the rule: a Decline written through
// user.answer_request is this node's answer.
// why a Decline of the user ends it too: every node honours the user's no,
// whichever member wrote it (c7_decline). The request's status is unchanged.
// why a stored Approval ends it too: it saves the auth checks of each pass,
// since AnswerAs would return the same Approval.
//
// note: the design is https://wiki.satforge.dev/doc/answer-actions-request-status-and-the-answer-op-5-8-vKOhxbyO0n
func (mod *Module) autoAnswer(ctx *astral.Context, v usermod.SwarmView, req *apphostapi.SignedRegisterIdentityRequest) ([]astral.Object, error) {
	// why the timeout first: an expired request stays in the set, and every
	// pass reads every request.
	if req.IsNil() || !time.Now().Before(req.Timeout.Time()) || v.Expelled(req.FiledBy) {
		return nil, nil
	}
	id, err := astral.ResolveObjectID(req)
	if err != nil {
		return nil, err
	}
	self := mod.node.Identity()
	if answeredBy(v, self, id) || declinedBy(v, mod.User.Identity(), id) {
		return nil, nil
	}

	out, err := mod.User.AnswerAs(ctx, self, id, true, usermod.AnswerAsNode)
	if errors.Is(err, usermod.ErrNoPower) || errors.Is(err, usermod.ErrRequestExpired) || errors.Is(err, usermod.ErrRequestFromFuture) {
		return nil, nil
	}
	return out, err
}

// answeredBy reports whether v holds an Approval or a Decline of the request
// id that issuer signed.
func answeredBy(v usermod.SwarmView, issuer *astral.Identity, id *astral.ObjectID) bool {
	return holds(v, func(a *user.SignedApproval) bool {
		return !a.IsNil() && a.Issuer.IsEqual(issuer) && a.RequestID.IsEqual(id)
	}) || declinedBy(v, issuer, id)
}

// declinedBy reports whether v holds a Decline of the request id that issuer
// signed. A zero issuer, as the user of an unclaimed node, declined nothing.
func declinedBy(v usermod.SwarmView, issuer *astral.Identity, id *astral.ObjectID) bool {
	return !issuer.IsZero() && holds(v, func(d *user.SignedDecline) bool {
		return !d.IsNil() && d.Issuer.IsEqual(issuer) && d.RequestID.IsEqual(id)
	})
}
