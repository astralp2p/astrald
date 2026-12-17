package apphost

import (
	"errors"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	userapi "github.com/astralp2p/astral-go/api/user"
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
// approval of its own app, and the walk for ManageSwarmAction decides a
// Privileged node's.
// why a request filed in the future writes nothing and reports no error: it
// is early, not wrong, and the reactor loop passes again at its FiledAt.
// why any answer of this node, or a Decline of the user, ends the rule: a
// Decline written through user.answer_request is this node's answer, and the
// user's vetoes it.
// why a stored Approval ends it too: it saves the auth checks of each pass,
// since AnswerAs would return the same Approval.
//
// note: the design is https://wiki.satforge.dev/doc/answer-actions-request-status-and-the-answer-op-5-8-vKOhxbyO0n
func (mod *Module) autoAnswer(ctx *astral.Context, v usermod.SwarmView, req *apphost.SignedRegisterIdentityRequest) ([]astral.Object, error) {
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
	if answeredBy(v, self, mod.User.Identity(), id) {
		return nil, nil
	}

	out, err := mod.User.AnswerAs(ctx, self, id, true)
	if errors.Is(err, usermod.ErrNoPower) || errors.Is(err, usermod.ErrRequestExpired) || errors.Is(err, usermod.ErrRequestFromFuture) {
		return nil, nil
	}
	return out, err
}

// answeredBy reports whether v holds an Approval or a Decline of the request
// id that node signed, or a Decline that swarmUser signed.
func answeredBy(v usermod.SwarmView, node, swarmUser *astral.Identity, id *astral.ObjectID) bool {
	return holds(v, func(a *userapi.SignedApproval) bool {
		return !a.IsNil() && a.Issuer.IsEqual(node) && a.RequestID != nil && a.RequestID.IsEqual(id)
	}) || holds(v, func(d *userapi.SignedDecline) bool {
		return !d.IsNil() && (d.Issuer.IsEqual(node) || d.Issuer.IsEqual(swarmUser)) && d.RequestID != nil && d.RequestID.IsEqual(id)
	})
}
