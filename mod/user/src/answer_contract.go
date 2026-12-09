package user

import (
	"fmt"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// contractRequestKind approves a ContractRequest under
// ApproveContractRequestAction: this node writes an Approval, proposes the
// link from itself to the filer, and signs that link as its issuer.
var contractRequestKind = answerKind{
	action:  contractRequestAction,
	approve: approveContractRequest,
}

// contractRequestAction returns the action actor needs to approve the
// contract request id.
func contractRequestAction(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject {
	return &user.ApproveContractRequestAction{Action: auth.NewAction(actor), RequestID: id}
}

// approveContractRequest returns this node's answer to the contract request
// id, stored as req, in the order the set admits it: the Approval, the
// proposal of the link from this node to the filer, and this node's signature
// on that link as its issuer. Each entry the set holds is returned as stored.
// It answers ErrNoPower when auth does not allow this node to approve id, or
// when the request asks for a permit no request may ask for.
//
// why one batch: the filer signs the link as its subject once the proposal
// and the issuer's signature reach it (signing rule 3), and the Approval is
// the trace of who answered.
// why the node's power too: this node is the issuer whoever calls, as for an
// app registration.
// why the deny-list here too: an external authority answers the action
// without its handler, and the link is signed here.
//
// note: the design is https://wiki.satforge.dev/doc/build-an-apps-permit-chain-through-its-hosting-node-ce6E8r8Xqj
func approveContractRequest(mod *Module, ctx *astral.Context, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
	r, _ := req.(*user.SignedContractRequest)
	if r.IsNil() {
		return nil, usermod.ErrNotAnswerable
	}
	if !mod.Auth.Authorize(ctx, contractRequestAction(mod.node.Identity(), id)) {
		return nil, usermod.ErrNoPower
	}
	for _, p := range r.Permits {
		if err := authmod.RequestablePermit(p); err != nil {
			return nil, fmt.Errorf("%w: %w", usermod.ErrNoPower, err)
		}
	}

	a, err := mod.approval(ctx, id)
	if err != nil {
		return nil, err
	}
	p, err := mod.proposal(ctx, id, r.ContractRequest)
	if err != nil {
		return nil, err
	}
	s, err := mod.issuerSignature(ctx, p)
	if err != nil {
		return nil, err
	}
	return []astral.Object{a, p, s}, nil
}

// proposal returns this node's proposal of the link that answers the request
// id, r: the one the set holds, else a new one signed by the node key.
//
// why the lookup: an ASN.1 signature is randomized, so a second proposal of
// the same link is a second entry, and the filer would sign both.
func (mod *Module) proposal(ctx *astral.Context, id *astral.ObjectID, r *user.ContractRequest) (*user.SignedContractProposal, error) {
	node := mod.node.Identity()
	if p := proposalOf(mod.swarmState, node, id); p != nil {
		return p, nil
	}

	p := &user.ContractProposal{Contract: mod.link(id, r), ProposedBy: node}
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(node), p)
	if err != nil {
		return nil, fmt.Errorf("sign the proposal: %w", err)
	}
	return &user.SignedContractProposal{ContractProposal: p, ProposedBySig: sig}, nil
}

// issuerSignature returns this node's signature on the contract that p
// proposes: the one the set holds, else a new one by the node key.
func (mod *Module) issuerSignature(ctx *astral.Context, p *user.SignedContractProposal) (*user.ContractSignature, error) {
	node := mod.node.Identity()
	proposalID, err := astral.ResolveObjectID(p)
	if err != nil {
		return nil, err
	}
	if s := signatureOf(mod.swarmState, proposalID, node); s != nil {
		return s, nil
	}

	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(node), p.Contract)
	if err != nil {
		return nil, fmt.Errorf("sign the contract: %w", err)
	}
	return &user.ContractSignature{ProposalID: proposalID, Signer: node, Sig: sig}, nil
}

// link returns the contract from this node to the filer of r, the request id:
// every permit of r, delegable one hop, so the filer passes it on to the
// identity r asks for. It expires at authmod.PermitExpiry of r, bound by this
// node's Privileged membership.
func (mod *Module) link(id *astral.ObjectID, r *user.ContractRequest) *auth.Contract {
	permits := make([]*auth.Permit, len(r.Permits))
	for i, p := range r.Permits {
		permits[i] = &auth.Permit{Action: p.Action, Constraints: p.Constraints, Delegation: 1}
	}
	return &auth.Contract{
		Issuer:    mod.node.Identity(),
		Subject:   r.FiledBy,
		Permits:   permits,
		ExpiresAt: authmod.PermitExpiry(r, authmod.PermitValidity, mod.privilegedUntil()),
		RequestID: id,
	}
}

// privilegedUntil returns the latest expiry of the active Privileged
// memberships of this node, or the zero time when it holds none or they
// cannot be read.
//
// note: a node that approves through a contract rather than its tier sets no
// bound; the walk still ends its link with that contract.
func (mod *Module) privilegedUntil() (until astral.Time) {
	userID, node := mod.Identity(), mod.node.Identity()
	if userID.IsZero() {
		return until
	}
	memberships, _ := mod.ActiveNodeContracts(userID)
	for _, c := range memberships {
		tier, _ := user.ContractTier(c.Contract)
		if tier == user.TierPrivilegedMember && c.Subject.IsEqual(node) && c.ExpiresAt.Time().After(until.Time()) {
			until = c.ExpiresAt
		}
	}
	return until
}

// proposalOf returns the proposal by proposer that v holds for the request
// id, or nil.
func proposalOf(v swarmstate.View, proposer *astral.Identity, id *astral.ObjectID) *user.SignedContractProposal {
	return findEntry(v, func(p *user.SignedContractProposal) bool {
		return !p.IsNil() && p.ProposedBy.IsEqual(proposer) && p.Contract != nil &&
			p.Contract.RequestID != nil && p.Contract.RequestID.IsEqual(id)
	})
}
