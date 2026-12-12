package swarmstate

import (
	"slices"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// admitAnswer admits an Approval or a Decline whose issuer is the user or a
// member.
//
// note: whether the issuer may answer the request is Authorize with the
// answer action at read, so the answer of any member enters.
func admitAnswer(set View, swarmUser *astral.Identity, obj astral.Object) Verdict {
	s, _ := answerSigning(obj)
	switch {
	case s.Signer.IsZero():
		return Reject
	case s.Signer.IsEqual(swarmUser):
		return Accept
	}
	return anchoredIf(IsMember(set, swarmUser, s.Signer))
}

// admitProposal admits a proposal, the answer that puts a contract up for its
// parties to sign, once its proposer is a member.
//
// why the contract checks: a signature names the parties of the contract, and
// readers of the proposal, like HasPermit, read every permit.
func admitProposal(set View, swarmUser *astral.Identity, p *user.SignedContractProposal) Verdict {
	if p.IsNil() || p.ProposedBy.IsZero() || p.Contract == nil {
		return Reject
	}
	c := p.Contract
	if c.Issuer.IsZero() || c.Subject.IsZero() || slices.Contains(c.Permits, nil) {
		return Reject
	}
	return anchoredIf(IsMember(set, swarmUser, p.ProposedBy))
}
