package swarmstate

import (
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// VerifySig checks that sig is the signature of signer on obj. It reads only
// its arguments, so every node gives the same answer.
type VerifySig func(signer *astral.Identity, sig *crypto.Signature, obj crypto.SignableTextObject) error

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
	if !ok {
		return Reject
	}

	// note: admitProposal admitted p, so p has a contract.
	c := p.Contract
	if !s.Signer.IsEqual(c.Issuer) && !s.Signer.IsEqual(c.Subject) {
		return Reject
	}
	if verify(s.Signer, s.Sig, c) != nil {
		return Reject
	}
	return Accept
}
