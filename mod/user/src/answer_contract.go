package user

import (
	"errors"
	"fmt"
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// contractRequestKind approves a ContractRequest under
// ApproveContractRequestAction: this node writes an Approval, proposes the
// link from itself to the filer, and signs that link as its issuer. This node
// answers a request it filed with its Approval and a direct link to the app.
// With as=user, the user is the issuer of the link and signs the Approval and
// the link, and this node proposes it (c7_contract_user).
//
// why the node key by default: this node issues the link (c7_default).
var contractRequestKind = answerKind{
	action:  contractRequestAction,
	signer:  usermod.AnswerAsNode,
	approve: approveContractRequest,
}

// contractRequestAction returns the action actor needs to approve the
// contract request id.
func contractRequestAction(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject {
	return &user.ApproveContractRequestAction{Action: auth.NewAction(actor), RequestID: id}
}

// approveContractRequest returns the answer to the contract request id,
// stored as req, in the order the set admits it: the Approval, this node's
// proposal of the link from the signer to the filer, and the signer's
// signature on that link as its issuer. The signer is this node, or the user
// for as=user. Each entry the set holds is returned as stored. It answers
// ErrNoPower when auth does not allow the signer to approve id, or when the
// request asks for a permit no request may ask for. A request this node
// filed is answered by approveOwnRequest, unless as=user.
//
// why one batch: the filer signs the link as its subject once the proposal
// and the issuer's signature reach it (signing rule 3), and the Approval is
// the trace of who answered.
// why the signer's power too: the signer is the issuer whoever calls, as for
// an app registration (c7_writecheck).
// why the deny-list here too: an external authority answers the action
// without its handler, and the link is signed here.
// why this node proposes a link of the user: the proposal is the node's
// trace of the answer, and the user key signs only what it issues.
// why a user link carries no bound: the user holds its authority by no
// contract, so only the request's validity ends the link.
// why the filer's own node takes the user link with as=user: the filer signs
// a link of another issuer as its subject, and links its app from it as from
// any other approver (apphost linkApp); appLink would issue the link from
// this node.
//
// note: the user gets "no power" on a node without ManageSwarmAction, and on
// the filer's node except through approveOwnRequest or as=user. On any other
// ManageSwarmAction holder the user's answer writes what this node's reactor
// writes.
// note: the design is https://wiki.satforge.dev/doc/build-an-apps-permit-chain-through-its-hosting-node-ce6E8r8Xqj
func approveContractRequest(mod *Module, ctx *astral.Context, as usermod.AnswerSigner, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
	r, _ := req.(*user.SignedContractRequest)
	if r.IsNil() {
		return nil, usermod.ErrNotAnswerable
	}
	if as != usermod.AnswerAsUser && r.FiledBy.IsEqual(mod.node.Identity()) {
		return mod.approveOwnRequest(ctx, id, r.ContractRequest)
	}
	signer, err := mod.signerID(as)
	if err != nil {
		return nil, err
	}
	if !mod.Auth.Authorize(ctx, contractRequestAction(signer, id)) {
		return nil, usermod.ErrNoPower
	}
	for _, p := range r.Permits {
		if err := authmod.RequestablePermit(p); err != nil {
			return nil, fmt.Errorf("%w: %w", usermod.ErrNoPower, err)
		}
	}

	a, err := mod.Approval(ctx, as, id)
	if err != nil {
		return nil, err
	}
	p, err := mod.proposal(ctx, id, r.ContractRequest, signer, mod.boundOf(as))
	if err != nil {
		return nil, err
	}
	s, err := mod.issuerSignature(ctx, p)
	if err != nil {
		return nil, err
	}
	return []astral.Object{a, p, s}, nil
}

// boundOf returns the latest expiry of a link the key as names issues: this
// node's ManageSwarmAction bound (manageSwarmUntil), or the zero time, no
// bound, for the user.
func (mod *Module) boundOf(as usermod.AnswerSigner) astral.Time {
	if as == usermod.AnswerAsUser {
		return astral.Time{}
	}
	return mod.manageSwarmUntil()
}

// approveOwnRequest returns this node's answer to the contract request id
// that it filed, r: its Approval and the contract from this node to the
// identity r asks for, each permit undelegable, signed by this node as both
// parties. Each entry the set holds is returned as stored. It answers
// ErrNoPower unless this node holds ManageSwarmAction and may issue each
// permit of r, and when this node holds no key of that identity.
//
// why a direct link: no other node may approve a request this node filed
// while it is the only ManageSwarmAction holder, as in a one-node world, and
// this node holds the key of each app it hosts (the decided default of the
// chain ticket).
// why only the user's answer reaches it: AuthorizeApproveContractRequest
// refuses the filer as the actor, so the AnswerContract reactor of this node
// never approves its own request.
func (mod *Module) approveOwnRequest(ctx *astral.Context, id *astral.ObjectID, r *user.ContractRequest) ([]astral.Object, error) {
	self := mod.node.Identity()
	if !mod.Holds(self, manageSwarmAction) || slices.ContainsFunc(r.Permits, func(p *auth.Permit) bool {
		return !mod.holdsPermit(ctx, self, p)
	}) {
		return nil, usermod.ErrNoPower
	}

	a, err := mod.Approval(ctx, usermod.AnswerAsNode, id)
	if err != nil {
		return nil, err
	}
	link, err := mod.appLink(ctx, id, r)
	if err != nil {
		return nil, err
	}
	return []astral.Object{a, link}, nil
}

// appLink returns the contract from this node to the identity r, the request
// id, asks for: the one the set holds, else a new one this node signs as both
// parties.
//
// why the lookup: an ASN.1 signature is randomized, so a second link of the
// same contract is a second entry.
func (mod *Module) appLink(ctx *astral.Context, id *astral.ObjectID, r *user.ContractRequest) (*auth.SignedContract, error) {
	self := mod.node.Identity()
	stored := findEntry(mod.swarmState, func(sc *auth.SignedContract) bool {
		return !sc.IsNil() && sc.RequestID != nil && sc.RequestID.IsEqual(id) &&
			sc.Issuer.IsEqual(self) && sc.Subject.IsEqual(r.Identity)
	})
	if stored != nil {
		return stored, nil
	}

	link := &auth.SignedContract{Contract: mod.link(id, r, self, r.Identity, mod.manageSwarmUntil(), 0)}
	err := mod.Auth.SignContract(ctx, link)
	switch {
	case errors.Is(err, &cryptomod.ErrKeyNotHeld{}):
		return nil, fmt.Errorf("%w: %w", usermod.ErrNoPower, err)
	case err != nil:
		return nil, fmt.Errorf("sign the app link: %w", err)
	}
	return link, nil
}

// proposal returns this node's proposal of the link from issuer that
// answers the request id, r, bound by bound: the one the set holds, else a
// new one signed by the node key.
//
// why the lookup: an ASN.1 signature is randomized, so a second proposal of
// the same link is a second entry, and the filer would sign both.
// why by issuer too: this node may propose its own link and the user's for
// one request, and an answer as=user must not return the node's link.
func (mod *Module) proposal(ctx *astral.Context, id *astral.ObjectID, r *user.ContractRequest, issuer *astral.Identity, bound astral.Time) (*user.SignedContractProposal, error) {
	node := mod.node.Identity()
	if p := proposalOf(mod.swarmState, node, issuer, id); p != nil {
		return p, nil
	}

	// why delegable one hop: the filer passes each permit on to the identity
	// r asks for.
	p := &user.ContractProposal{Contract: mod.link(id, r, issuer, r.FiledBy, bound, 1), ProposedBy: node}
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(node), p)
	if err != nil {
		return nil, fmt.Errorf("sign the proposal: %w", err)
	}
	return &user.SignedContractProposal{ContractProposal: p, ProposedBySig: sig}, nil
}

// issuerSignature returns the signature of the issuer of the contract that p
// proposes on that contract: the one the set holds, else a new one by the
// issuer's key.
func (mod *Module) issuerSignature(ctx *astral.Context, p *user.SignedContractProposal) (*user.ContractSignature, error) {
	issuer := p.Contract.Issuer
	proposalID, err := astral.ResolveObjectID(p)
	if err != nil {
		return nil, err
	}
	if s := signatureOf(mod.swarmState, proposalID, issuer); s != nil {
		return s, nil
	}

	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(issuer), p.Contract)
	if err != nil {
		return nil, fmt.Errorf("sign the contract: %w", err)
	}
	return &user.ContractSignature{ProposalID: proposalID, Signer: issuer, Sig: sig}, nil
}

// link returns the contract from issuer to subject that answers r, the
// request id: every permit of r, delegable delegation hops. It expires at
// authmod.PermitExpiry of r, bound by bound, the expiry of the contract the
// issuer holds its authority by; a zero bound sets none.
func (mod *Module) link(id *astral.ObjectID, r *user.ContractRequest, issuer, subject *astral.Identity, bound astral.Time, delegation astral.Uint8) *auth.Contract {
	permits := make([]*auth.Permit, len(r.Permits))
	for i, p := range r.Permits {
		permits[i] = &auth.Permit{Action: p.Action, Constraints: p.Constraints, Delegation: delegation}
	}
	return &auth.Contract{
		Issuer:    issuer,
		Subject:   subject,
		Permits:   permits,
		ExpiresAt: authmod.PermitExpiry(r, authmod.PermitValidity, bound),
		RequestID: id,
	}
}

// manageSwarmUntil returns when this node stops holding ManageSwarmAction
// (heldUntil): the latest end of its ManageSwarmAction contracts that count
// now, each cut at the earliest end along its counting chain and at the end
// of this node's Membership, or the zero time when it holds none or they
// cannot be read.
//
// why the Membership too: admission takes a contract this node issues only
// while its Membership lasts as long (issuerRooted).
// note: a node that approves through another contract than ManageSwarmAction
// sets no bound; the walk still ends its link with that contract.
func (mod *Module) manageSwarmUntil() astral.Time {
	return mod.heldUntil(mod.node.Identity(), manageSwarmAction)
}

// proposalOf returns the proposal by proposer that v holds of a link from
// issuer for the request id, or nil.
func proposalOf(v swarmstate.View, proposer, issuer *astral.Identity, id *astral.ObjectID) *user.SignedContractProposal {
	return findEntry(v, func(p *user.SignedContractProposal) bool {
		return !p.IsNil() && p.ProposedBy.IsEqual(proposer) && p.Contract != nil && p.Contract.Issuer.IsEqual(issuer) &&
			p.Contract.RequestID != nil && p.Contract.RequestID.IsEqual(id)
	})
}
