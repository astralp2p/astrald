package apphost

import (
	"errors"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// autoApproveContract is the AutoApproveContract reactor: while
// contract_auto_approve is on, it approves an open contract request of any
// member through AnswerAs, as this node, or as the user when this node may not
// approve it and stores the user's key. Auth decides whether the signer may: a
// refusal writes nothing.
//
// why the user too: no node approves a request it filed, unless it asks for
// actions that apps own, so in a one-node swarm only the user's key approves.
// why a contract that names the request ends the rule, and not an Approval: a
// restart may cut an answer after its Approval, and AnswerAs returns the
// stored entries with the missing one.
func (mod *Module) autoApproveContract(ctx *astral.Context, v usermod.SwarmView, req *userapi.SignedContractRequest) ([]astral.Object, error) {
	if !mod.config.ContractAutoApprove || req.IsNil() || !time.Now().Before(req.Timeout.Time()) || v.Expelled(req.FiledBy) {
		return nil, nil
	}
	id, err := astral.ResolveObjectID(req)
	if err != nil {
		return nil, err
	}
	self, swarmUser := mod.node.Identity(), mod.User.Identity()
	if declinedBy(v, self, swarmUser, id) || hasContractFor(v, id) {
		return nil, nil
	}

	out, err := mod.User.AnswerAs(ctx, self, id, true)
	if errors.Is(err, usermod.ErrNoPower) && !swarmUser.IsZero() && mod.holdsKey(swarmUser) {
		out, err = mod.User.AnswerAs(ctx, swarmUser, id, true)
	}
	if errors.Is(err, usermod.ErrNoPower) || errors.Is(err, usermod.ErrRequestExpired) || errors.Is(err, usermod.ErrRequestFromFuture) {
		return nil, nil
	}
	return out, err
}

// hasContractFor reports whether v holds a contract that names the request id.
func hasContractFor(v usermod.SwarmView, id *astral.ObjectID) bool {
	return holds(v, func(sc *authapi.SignedContract) bool {
		return !sc.IsNil() && sc.RequestID != nil && sc.RequestID.IsEqual(id)
	})
}
