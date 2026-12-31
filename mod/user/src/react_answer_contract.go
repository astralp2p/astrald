package user

import (
	"errors"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// answerContract approves, as this node, an open ContractRequest of a manager
// filer that this node has not answered.
// why only a manager filer: the link gives the filer every clause, so another member's request waits for a person.
// why not for actions that apps own: a person answers each, as for an app registration.
// Design: https://wiki.satforge.dev/doc/build-an-apps-permit-chain-through-its-hosting-node-ce6E8r8Xqj
func (mod *Module) answerContract(ctx *astral.Context, v usermod.SwarmView, req *userapi.SignedContractRequest) ([]astral.Object, error) {
	if req.IsNil() || authmod.AreAppActions(req.Permits) || !time.Now().Before(req.Timeout.Time()) || v.Expelled(req.FiledBy) ||
		!mod.Auth.Authorize(ctx, &userapi.SwarmManagerRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(req.FiledBy)}}) {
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

	out, err := mod.AnswerAs(ctx, self, id, true)
	if errors.Is(err, usermod.ErrNoPower) || errors.Is(err, usermod.ErrRequestExpired) || errors.Is(err, usermod.ErrRequestFromFuture) {
		return nil, nil
	}
	return out, err
}

// answeredContract reports whether node or swarmUser declined id, or node signed its proposal for id.
func answeredContract(v swarmstate.View, node, swarmUser *astral.Identity, id *astral.ObjectID) bool {
	if declineOf(v, node, id) != nil || declineOf(v, swarmUser, id) != nil {
		return true
	}
	p := proposalOf(v, node, node, id)
	if p == nil {
		return false
	}
	proposalID, err := astral.ResolveObjectID(p)
	return err == nil && signatureOf(v, proposalID, node) != nil
}
