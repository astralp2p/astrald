package swarmstate

import (
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// Signing is the one signature an entry carries: Sig is the signature of
// Signer on Body.
type Signing struct {
	Signer *astral.Identity
	Sig    *crypto.Signature
	Body   crypto.SignableTextObject
}

// SigningOf returns the signer, the signature and the signed body of a
// request, an answer or a proposal, and false for any other kind. An entry
// without a body gives the zero Signing.
//
// why one accessor: admission anchors an entry on the key that signs it, so
// the store's Verify and the anchor rules read the signer from one place.
func SigningOf(obj astral.Object) (Signing, bool) {
	var s Signing
	switch e := obj.(type) {
	case *user.SignedContractRequest:
		if !e.IsNil() {
			s = Signing{e.FiledBy, e.FiledBySig, e.ContractRequest}
		}
	case *user.SignedExpelRequest:
		if !e.IsNil() {
			s = Signing{e.FiledBy, e.FiledBySig, e.ExpelRequest}
		}
	case *user.SignedApphostRegisterIdentityRequest:
		if !e.IsNil() {
			s = Signing{e.FiledBy, e.FiledBySig, e.ApphostRegisterIdentityRequest}
		}
	case *user.SignedJoinRequest:
		if !e.IsNil() {
			s = Signing{e.Carrier, e.CarrierSig, e.JoinRequest}
		}
	case *user.SignedApproval:
		if !e.IsNil() {
			s = Signing{e.Issuer, e.IssuerSig, e.Approval}
		}
	case *user.SignedDecline:
		if !e.IsNil() {
			s = Signing{e.Issuer, e.IssuerSig, e.Decline}
		}
	case *user.SignedContractProposal:
		if !e.IsNil() {
			s = Signing{e.ProposedBy, e.ProposedBySig, e.ContractProposal}
		}
	default:
		return Signing{}, false
	}
	return s, true
}
