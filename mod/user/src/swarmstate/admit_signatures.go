package swarmstate

import (
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// VerifySig checks that sig is the signature of signer on obj. It reads only
// its arguments, so every node gives the same answer.
type VerifySig func(signer *astral.Identity, sig *crypto.Signature, obj crypto.SignableTextObject) error

// Signed is an entry one key signs: Sig is the signature of Signer on Body.
type Signed struct {
	Signer *astral.Identity
	Sig    *crypto.Signature
	Body   crypto.SignableTextObject
}

// SignedOf returns the signer, the signature and the signed body of a
// request, an answer or a proposal, and false for any other kind. An entry
// without a body gives the zero Signed.
//
// why one accessor: admission anchors an entry on the key that signs it, so
// the store's Verify and the anchor rules read the signer from one place.
func SignedOf(obj astral.Object) (Signed, bool) {
	var s Signed
	switch e := obj.(type) {
	case *user.SignedContractRequest:
		if !e.IsNil() {
			s = Signed{e.FiledBy, e.FiledBySig, e.ContractRequest}
		}
	case *user.SignedExpelRequest:
		if !e.IsNil() {
			s = Signed{e.FiledBy, e.FiledBySig, e.ExpelRequest}
		}
	case *user.SignedApphostRegisterIdentityRequest:
		if !e.IsNil() {
			s = Signed{e.FiledBy, e.FiledBySig, e.ApphostRegisterIdentityRequest}
		}
	case *user.SignedJoinRequest:
		if !e.IsNil() {
			s = Signed{e.Carrier, e.CarrierSig, e.JoinRequest}
		}
	case *user.SignedApproval:
		if !e.IsNil() {
			s = Signed{e.Issuer, e.IssuerSig, e.Approval}
		}
	case *user.SignedDecline:
		if !e.IsNil() {
			s = Signed{e.Issuer, e.IssuerSig, e.Decline}
		}
	case *user.SignedContractProposal:
		if !e.IsNil() {
			s = Signed{e.ProposedBy, e.ProposedBySig, e.ContractProposal}
		}
	default:
		return Signed{}, false
	}
	return s, true
}

// admitSignature admits a party's signature on a proposed contract once the
// set holds the proposal. Signer must be the issuer or the subject of the
// contract, and Sig must verify against the contract body.
//
// note: the entry carries no signature of its own, so this check is its only
// one.
func admitSignature(set View, verify VerifySig, s *user.ContractSignature) Verdict {
	if s == nil || s.ProposalID == nil || s.Signer.IsZero() || s.Sig == nil {
		return Reject
	}
	obj, ok := set.Get(s.ProposalID)
	if !ok {
		return NotYet
	}

	// why Reject: an entry ID names one content, so the entry never becomes a
	// proposal.
	p, ok := obj.(*user.SignedContractProposal)
	if !ok || p.IsNil() || p.Contract == nil {
		return Reject
	}
	c := p.Contract
	if !s.Signer.IsEqual(c.Issuer) && !s.Signer.IsEqual(c.Subject) {
		return Reject
	}
	if verify(s.Signer, s.Sig, c) != nil {
		return Reject
	}
	return Accept
}
