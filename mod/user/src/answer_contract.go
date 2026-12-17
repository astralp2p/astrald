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

// contractRequestKind approves a ContractRequest under
// ApproveContractRequestAction: the signer writes an Approval and signs, as
// the issuer, the link to the filer that this node proposes.
var contractRequestKind = answerKind{
	action:  contractRequestAction,
	approve: approveContractRequest,
}

// contractRequestAction returns the action actor needs to approve the
// contract request id.
func contractRequestAction(actor *astral.Identity, id *astral.ObjectID) authapi.ActionObject {
	return &userapi.ApproveContractRequestAction{Action: authapi.NewAction(actor), RequestID: id}
}

// approveContractRequest returns signer's answer to the contract request id,
// stored as req, in the order the set admits it: the Approval, this node's
// proposal of the link from signer to the filer, and signer's signature on
// that link as its issuer. Each entry the set holds is returned as stored. It
// answers ErrNoPower when the request asks for a permit no request may ask
// for.
//
// why this node proposes whoever signs: the set admits a proposal only from a
// member, and the user is none.
// why one batch: the filer signs the link as its subject once the proposal
// and the issuer's signature reach it (signing rule 3), and the Approval is
// the trace of who answered.
// why the deny-list here too: an external authority answers the action
// without its handler, and the link is signed here.
//
// note: AuthorizeApproveContractRequest refuses the filer as signer, so the
// filer's node approves its own request as the user.
// note: the design is https://wiki.satforge.dev/doc/build-an-apps-permit-chain-through-its-hosting-node-ce6E8r8Xqj
func approveContractRequest(mod *Module, ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
	r, _ := req.(*userapi.SignedContractRequest)
	if r.IsNil() {
		return nil, usermod.ErrNotAnswerable
	}
	for _, p := range r.Permits {
		if err := authmod.RequestablePermit(p); err != nil {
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
// of r that answers the request id: the one the set holds, else a new one
// signed by the node key. The link carries every permit of r, delegable one
// hop since the filer passes each on to the identity r asks for. It expires
// at authmod.PermitExpiry of r, bound by the expiry of this node's Membership
// when this node is its issuer.
//
// why the lookup: an ASN.1 signature is randomized, so a second proposal of
// the same link is a second entry, and the filer would sign both.
func (mod *Module) proposal(ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, r *userapi.ContractRequest) (*userapi.SignedContractProposal, error) {
	node := mod.node.Identity()
	if p := proposalOf(mod.swarmState, node, signer, id); p != nil {
		return p, nil
	}

	permits := make([]*authapi.Permit, len(r.Permits))
	for i, p := range r.Permits {
		permits[i] = &authapi.Permit{Action: p.Action, Constraints: p.Constraints, Delegation: 1}
	}
	var until astral.Time
	if ac := mod.ActiveContract(); ac != nil && signer.IsEqual(node) {
		until = ac.ExpiresAt
	}
	p := &userapi.ContractProposal{
		Contract: &authapi.Contract{
			Issuer:    signer,
			Subject:   r.FiledBy,
			Permits:   permits,
			ExpiresAt: authmod.PermitExpiry(r, authmod.PermitValidity, until),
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

// issuerSignature returns signer's signature on the contract that p proposes:
// the one the set holds, else a new one by the key of signer.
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

// proposalOf returns the proposal by proposer of a contract by issuer that v
// holds for the request id, or nil.
func proposalOf(v swarmstate.View, proposer, issuer *astral.Identity, id *astral.ObjectID) *userapi.SignedContractProposal {
	return findEntry(v, func(p *userapi.SignedContractProposal) bool {
		return !p.IsNil() && p.ProposedBy.IsEqual(proposer) && p.Contract != nil && p.Contract.Issuer.IsEqual(issuer) &&
			p.Contract.RequestID != nil && p.Contract.RequestID.IsEqual(id)
	})
}
