package user

import (
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// why no Approval: the signer's signature is the answer, and with the joiner's it completes the membership.
var joinKind = answerKind{
	action:  joinAction,
	approve: approveJoinRequest,
}

// note: a request with invalid powers asks for none here, and the proposal of its membership refuses it.
func joinAction(actor *astral.Identity, _ *astral.ObjectID, req astral.Object) auth.Authorizable {
	r := req.(*userapi.SignedJoinRequest)
	words, _ := userapi.ParsePowers(string(r.Powers))
	return adoptAction(actor, r.Joiner, words)
}

// approveJoinRequest returns signer's signature on the membership the carrier
// proposed for req, the one the set holds or a new one.
// note: admission checked the joiner's signature, so the set holding it is the check.
func approveJoinRequest(mod *Module, ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
	r := req.(*userapi.SignedJoinRequest)
	if mod.isBanned(r.Joiner) || mod.isBanned(r.Carrier) {
		return nil, userapi.ErrExpelled
	}

	body, err := joinProposal(signer, id, r.JoinRequest)
	if err != nil {
		return nil, err
	}
	p := proposalIn(mod.swarmState, body)
	if p == nil {
		return nil, usermod.ErrNoJoinProposal
	}
	proposalID, err := astral.ResolveObjectID(p)
	if err != nil {
		return nil, err
	}
	if signatureOf(mod.swarmState, proposalID, r.Joiner) == nil {
		return nil, usermod.ErrJoinerNotSigned
	}
	if s := signatureOf(mod.swarmState, proposalID, signer); s != nil {
		return []astral.Object{s}, nil
	}
	// why: a second membership would promote a member; admission cannot check "in force", which reads the clock.
	if membershipIn(mod.swarmState, mod.Identity(), r.Joiner, time.Now()) != nil {
		return nil, usermod.ErrNodeAlreadyMember
	}

	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(signer), p.Contract)
	if err != nil {
		return nil, fmt.Errorf("sign the membership: %w", err)
	}
	return []astral.Object{&userapi.ContractSignature{ProposalID: proposalID, Signer: signer, Sig: sig}}, nil
}
