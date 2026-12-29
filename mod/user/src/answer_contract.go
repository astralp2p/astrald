package user

import (
	"fmt"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

var contractRequestKind = answerKind{
	action:  contractRequestAction,
	decline: declineContractRequestAction,
	approve: approveContractRequest,
}

func contractRequestAction(actor *astral.Identity, id *astral.ObjectID, _ astral.Object) authapi.Authorizable {
	return &userapi.ApproveContractRequestAction{Check: authapi.NewCheck(actor), RequestID: id}
}

// why the role and not the approve action: a request nobody may approve, such as one whose filer left the swarm, can
// still be declined.
func declineContractRequestAction(actor *astral.Identity, _ *astral.ObjectID) authapi.Authorizable {
	return &userapi.SwarmManagerRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(actor)}}
}

// approveContractRequest returns signer's Approval, this node's proposal of
// the link from signer to the filer, and signer's signature on it, in the
// order the set admits them.
// why the clause check here too: an external authority answers the action without mayApprove.
// Design: https://wiki.satforge.dev/doc/build-an-apps-permit-chain-through-its-hosting-node-ce6E8r8Xqj
func approveContractRequest(mod *Module, ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
	r, _ := req.(*userapi.SignedContractRequest)
	if r.IsNil() {
		return nil, usermod.ErrNotAnswerable
	}
	for _, p := range r.Permits {
		if err := authapi.ValidateClause(p, true); err != nil {
			return nil, fmt.Errorf("%w: %w", usermod.ErrNoPower, err)
		}
	}

	out, err := mod.answerOf(ctx, signer, id, true)
	if err != nil {
		return nil, err
	}
	p, err := mod.proposal(ctx, signer, id, r.ContractRequest)
	if err != nil {
		return nil, err
	}
	s, err := mod.issuerSignature(ctx, signer, p)
	if err != nil {
		return nil, err
	}
	return append(out, p, s), nil
}

// proposal returns this node's proposal of the link from signer to the filer
// of r: the one the set holds, else a new one.
// why Delegation 1: the filer passes each clause on to the identity r asks for.
func (mod *Module) proposal(ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, r *userapi.ContractRequest) (*userapi.SignedContractProposal, error) {
	node := mod.node.Identity()
	if p := proposalOf(mod.swarmState, node, signer, id); p != nil {
		return p, nil
	}

	clauses := make([]*authapi.Clause, len(r.Permits))
	for i, p := range r.Permits {
		clauses[i] = &authapi.Clause{Type: p.Type, Constraints: p.Constraints, Delegation: 1}
	}
	var until astral.Time
	if ac := mod.ActiveContract(); ac != nil && signer.IsEqual(node) {
		until = ac.ExpiresAt
	}
	p := &userapi.ContractProposal{
		Contract: &authapi.Contract{
			Issuer:    signer,
			Subject:   r.FiledBy,
			Clauses:   clauses,
			ExpiresAt: authmod.ClauseExpiry(r, until),
			RequestID: id,
		},
		ProposedBy: node,
	}
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(node), p)
	if err != nil {
		return nil, fmt.Errorf("sign the proposal: %w", err)
	}
	return &userapi.SignedContractProposal{ContractProposal: p, ProposedBySig: sig}, nil
}

func (mod *Module) issuerSignature(ctx *astral.Context, signer *astral.Identity, p *userapi.SignedContractProposal) (*userapi.ContractSignature, error) {
	proposalID, err := astral.ResolveObjectID(p)
	if err != nil {
		return nil, err
	}
	if s := signatureOf(mod.swarmState, proposalID, signer); s != nil {
		return s, nil
	}

	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(signer), p.Contract)
	if err != nil {
		return nil, fmt.Errorf("sign the contract: %w", err)
	}
	return &userapi.ContractSignature{ProposalID: proposalID, Signer: signer, Sig: sig}, nil
}

func proposalOf(v swarmstate.View, proposer, issuer *astral.Identity, id *astral.ObjectID) *userapi.SignedContractProposal {
	return findEntry(v, func(p *userapi.SignedContractProposal) bool {
		return !p.IsNil() && p.ProposedBy.IsEqual(proposer) && p.Contract != nil && p.Contract.Issuer.IsEqual(issuer) &&
			p.Contract.RequestID != nil && p.Contract.RequestID.IsEqual(id)
	})
}
