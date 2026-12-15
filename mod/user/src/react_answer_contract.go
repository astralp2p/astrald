package user

import (
	"errors"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// answerContract is the AnswerContract reactor: it approves, as this node, an
// open ContractRequest of a ManageSwarmAction holder that is not expelled and
// that this node has not answered, through AnswerAs. Auth decides whether this
// node may: a refusal writes nothing.
//
// why only a ManageSwarmAction holder as filer: the link names the filer as
// its subject with delegation 1, so the filer holds every permit itself.
// Answered on its own for a filer without ManageSwarmAction, the link would
// give that filer, and any app it hosts, the powers of ManageSwarmAction, the
// user's key object included, with no person involved. Such a request waits
// for the user's user.answer_request on a ManageSwarmAction holder that did
// not file it.
// why no other check of its own: power comes only from the handlers of
// ApproveContractRequestAction, so the management contracts of this node and
// the permits it holds decide (AuthorizeApproveContractRequest).
// why a request filed in the future writes nothing and reports no error: it
// is early, not wrong, and the reactor loop passes again at its FiledAt.
// why a Decline of this node ends the rule: a Decline written through
// user.answer_request is this node's answer.
// why a Decline of the user ends it too: every node honours the user's no,
// whichever member wrote it (c7_decline). The request's status is unchanged.
// why this node's signature on its proposal ends it too: it is the last entry
// of an approval, so a pass after a restart that cut the batch short
// finishes it, and a stored batch saves the auth checks of each pass.
//
// note: the design is https://wiki.satforge.dev/doc/build-an-apps-permit-chain-through-its-hosting-node-ce6E8r8Xqj
func (mod *Module) answerContract(ctx *astral.Context, v usermod.SwarmView, req *user.SignedContractRequest) ([]astral.Object, error) {
	// why the timeout first: an expired request stays in the set, and every
	// pass reads every request.
	if req.IsNil() || !time.Now().Before(req.Timeout.Time()) || v.Expelled(req.FiledBy) ||
		!mod.Holds(req.FiledBy, manageSwarmAction) {
		return nil, nil
	}
	id, err := astral.ResolveObjectID(req)
	if err != nil {
		return nil, err
	}
	self := mod.node.Identity()
	if answeredContract(v, self, mod.Identity(), id) {
		return nil, nil
	}

	out, err := mod.AnswerAs(ctx, self, id, true, usermod.AnswerAsNode)
	if errors.Is(err, usermod.ErrNoPower) || errors.Is(err, usermod.ErrRequestExpired) || errors.Is(err, usermod.ErrRequestFromFuture) {
		return nil, nil
	}
	return out, err
}

// answeredContract reports whether v holds the Decline of the request id by
// node or by swarmUser, or the signature of node on its proposal of its own
// link for id.
//
// why its own link: node also proposes the user's link for an answer as=user,
// which the user, not node, signs as its issuer.
func answeredContract(v swarmstate.View, node, swarmUser *astral.Identity, id *astral.ObjectID) bool {
	if declineOf(v, node, id) != nil || (!swarmUser.IsZero() && declineOf(v, swarmUser, id) != nil) {
		return true
	}
	p := proposalOf(v, node, node, id)
	if p == nil {
		return false
	}
	proposalID, err := astral.ResolveObjectID(p)
	return err == nil && signatureOf(v, proposalID, node) != nil
}
