package swarmplant

import (
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
)

// validity is how long a membership or a link a scenario builds lasts.
const validity = time.Hour

// powerValidity is how long a management contract a scenario builds lasts.
//
// why shorter than validity: admission refuses a management contract that
// outlasts every Membership of its subject (admitManagement), and the
// Membership of a scenario is built a moment earlier.
const powerValidity = validity / 2

// Signer signs as one identity.
type Signer struct {
	ID   *astral.Identity
	sign func(ctx *astral.Context, hash []byte) (*crypto.Signature, error)
}

// Sign returns the signature of the signer on obj, the ASN.1 signature on its
// hash, which is what a set verifies.
func (s Signer) Sign(ctx *astral.Context, obj crypto.SignableObject) (*crypto.Signature, error) {
	return s.sign(ctx, obj.SignableHash())
}

// Throwaway returns a signer with a new key that no node holds.
func Throwaway() Signer {
	key := secp256k1.New()
	return Signer{
		ID: secp256k1.Identity(secp256k1.PublicKey(key)),
		sign: func(_ *astral.Context, hash []byte) (*crypto.Signature, error) {
			return secp256k1mod.SignASN1(key, hash)
		},
	}
}

// Request returns the ContractRequest that filer files for a new app and signs,
// asking for each of actions as a permit.
func Request(ctx *astral.Context, filer Signer, actions ...string) (*user.SignedContractRequest, error) {
	permits := make([]*auth.Permit, len(actions))
	for i, action := range actions {
		permits[i] = &auth.Permit{Action: astral.String8(action)}
	}
	body := user.NewContractRequest(filer.ID, astral.GenerateIdentity(), permits)
	sig, err := filer.Sign(ctx, body)
	if err != nil {
		return nil, err
	}
	return &user.SignedContractRequest{ContractRequest: body, FiledBySig: sig}, nil
}

// Decline returns the Decline of the request requestID that issuer signs.
func Decline(ctx *astral.Context, issuer Signer, requestID *astral.ObjectID) (*user.SignedDecline, error) {
	body := user.NewDecline(issuer.ID, requestID)
	sig, err := issuer.Sign(ctx, body)
	if err != nil {
		return nil, err
	}
	return &user.SignedDecline{Decline: body, IssuerSig: sig}, nil
}

// Batch is the answer of an approver to a ContractRequest, as a node writes it:
// its Approval, its proposal of the link to the filer, and its signature on
// that link as the issuer.
type Batch struct {
	Approval  *user.SignedApproval
	Proposal  *user.SignedContractProposal
	Signature *user.ContractSignature
}

// Entries returns the entries of the batch in the order a set admits them.
func (b *Batch) Entries() []astral.Object {
	return []astral.Object{b.Approval, b.Proposal, b.Signature}
}

// Approve returns the batch of approver for the request req: one link from
// approver to the filer, with each permit of req delegable one hop.
func Approve(ctx *astral.Context, approver Signer, req *user.SignedContractRequest) (*Batch, error) {
	requestID, err := astral.ResolveObjectID(req)
	if err != nil {
		return nil, err
	}
	permits := make([]*auth.Permit, len(req.Permits))
	for i, p := range req.Permits {
		permits[i] = &auth.Permit{Action: p.Action, Delegation: 1}
	}
	link := &auth.Contract{
		Issuer:    approver.ID,
		Subject:   req.FiledBy,
		Permits:   permits,
		ExpiresAt: astral.Time(time.Now().Add(validity)),
		RequestID: requestID,
	}

	approval := user.NewApproval(approver.ID, requestID)
	approvalSig, err := approver.Sign(ctx, approval)
	if err != nil {
		return nil, err
	}
	proposal := &user.ContractProposal{Contract: link, ProposedBy: approver.ID}
	proposalSig, err := approver.Sign(ctx, proposal)
	if err != nil {
		return nil, err
	}
	signed := &user.SignedContractProposal{ContractProposal: proposal, ProposedBySig: proposalSig}
	proposalID, err := astral.ResolveObjectID(signed)
	if err != nil {
		return nil, err
	}
	linkSig, err := approver.Sign(ctx, link)
	if err != nil {
		return nil, err
	}
	return &Batch{
		Approval:  &user.SignedApproval{Approval: approval, IssuerSig: approvalSig},
		Proposal:  signed,
		Signature: &user.ContractSignature{ProposalID: proposalID, Signer: approver.ID, Sig: linkSig},
	}, nil
}

// Countersign returns the signature of subject, the subject of the link of b,
// on that link.
func Countersign(ctx *astral.Context, subject Signer, b *Batch) (*user.ContractSignature, error) {
	sig, err := subject.Sign(ctx, b.Proposal.Contract)
	if err != nil {
		return nil, err
	}
	return &user.ContractSignature{ProposalID: b.Signature.ProposalID, Signer: subject.ID, Sig: sig}, nil
}

// Membership returns the Membership that userSigner issues to subject, signed
// by both.
func Membership(ctx *astral.Context, userSigner, subject Signer) (*auth.SignedContract, error) {
	c, err := user.NewMembership(userSigner.ID, subject.ID, nil, validity)
	if err != nil {
		return nil, err
	}
	return signBoth(ctx, userSigner, subject, c)
}

// Management returns the management contract of action, a management permit,
// that userSigner issues to subject, signed by both.
func Management(ctx *astral.Context, userSigner, subject Signer, action string) (*auth.SignedContract, error) {
	c, err := user.NewManagementContract(userSigner.ID, subject.ID, action, astral.Time(time.Now().Add(powerValidity)))
	if err != nil {
		return nil, err
	}
	return signBoth(ctx, userSigner, subject, c)
}

// signBoth returns c signed by issuer and subject.
func signBoth(ctx *astral.Context, issuer, subject Signer, c *auth.Contract) (*auth.SignedContract, error) {
	issuerSig, err := issuer.Sign(ctx, c)
	if err != nil {
		return nil, err
	}
	subjectSig, err := subject.Sign(ctx, c)
	if err != nil {
		return nil, err
	}
	return &auth.SignedContract{Contract: c, IssuerSig: issuerSig, SubjectSig: subjectSig}, nil
}

// Expulsion returns the expulsion of subject that userSigner signs.
func Expulsion(ctx *astral.Context, userSigner Signer, subject *astral.Identity) (*user.SignedExpulsion, error) {
	body := &user.Expulsion{Issuer: userSigner.ID, Subject: subject, ExpelledAt: astral.Now()}
	sig, err := userSigner.Sign(ctx, body)
	if err != nil {
		return nil, err
	}
	return &user.SignedExpulsion{Expulsion: body, IssuerSig: sig}, nil
}
