package swarmstate

import (
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// admitAnswer admits an Approval or a Decline once the set holds the request
// its RequestID names and its issuer is the user or a member.
//
// why the request first: who may see an answer depends on its request, so no
// reader meets an answer it cannot place.
// why Reject for an entry that is no request: an entry ID names one content,
// so the entry never becomes a request. An answer to an answer would let a
// member build a chain of any length, which Load admits one level per pass.
// note: whether the issuer may answer the request is Authorize with the
// answer action at read, so the answer of any member enters.
func admitAnswer(set View, kinds Kinds, swarmUser *astral.Identity, obj astral.Object) Verdict {
	s, _ := answerSigning(obj)
	requestID := answeredRequest(obj)
	if s.Signer.IsZero() || requestID == nil {
		return Reject
	}
	request, ok := set.Get(requestID)
	if !ok {
		return NotYet
	}
	if _, ok := kinds.Requests[request.ObjectType()]; !ok {
		return Reject
	}
	return anchoredIf(s.Signer.IsEqual(swarmUser) || IsMember(set, swarmUser, s.Signer))
}

// answeredRequest returns the RequestID of an Approval or a Decline, and nil
// when obj is neither or names no request.
func answeredRequest(obj astral.Object) *astral.ObjectID {
	switch e := obj.(type) {
	case *user.SignedApproval:
		if !e.IsNil() {
			return e.RequestID
		}
	case *user.SignedDecline:
		if !e.IsNil() {
			return e.RequestID
		}
	}
	return nil
}

// admitProposal admits a proposal, the answer that puts a contract up for its
// parties to sign, once its proposer is a member.
//
// why the contract checks: a signature names the parties of the contract, and
// readers of the proposal, like HasClause, read every clause.
func admitProposal(set View, swarmUser *astral.Identity, p *user.SignedContractProposal) Verdict {
	if p.IsNil() || p.ProposedBy.IsZero() || p.Contract == nil {
		return Reject
	}
	c := p.Contract
	if c.Issuer.IsZero() || c.Subject.IsZero() || !validClauses(c) {
		return Reject
	}
	return anchoredIf(IsMember(set, swarmUser, p.ProposedBy))
}
