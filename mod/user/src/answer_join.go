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

// joinKind approves a join request under ApproveJoinAction with the signature
// of the signer on the membership that answers it.
//
// why no Approval: the signer's signature is the answer, and with the
// joiner's it completes the membership (join decision 2a).
// why the action decides who answers: its handler allows the user, and this
// node when it holds the manage_swarm power.
var joinKind = answerKind{
	action:  joinAction,
	approve: approveJoinRequest,
}

// joinAction returns the action actor needs to approve the join request id.
func joinAction(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject {
	return &userapi.ApproveJoinAction{Action: auth.NewAction(actor), RequestID: id}
}

// approveJoinRequest returns the signature of signer, the user or this node, on
// the membership that answers the join request req, whose entry ID is id: the
// one the set holds, else a new one the key of signer signs. It refuses an
// expelled joiner or carrier, a request whose proposal the set lacks, a
// proposal the joiner has not signed, and a new signature for a joiner whose
// membership in force the set holds.
//
// why the one body joinProposal builds: it fixes the issuer, the joiner, the
// powers, the expiry and the carrier as proposer, so the signer signs what the
// request asks for or declines (join decision 9).
// why the signer is the issuer: the carrier filed the proposal of one issuer,
// so a signer that is not that issuer finds none.
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the signer is a second entry and can assemble a second membership.
// note: admission checked the joiner's signature against the contract of the
// proposal, so the set holding it is the check.
// note: a key that a signer binding holds, such as a Coldcard's, signs after
// a press; nothing is written before the op adds the signature.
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
	// why: a join never changes the powers of a member in force, and the walk
	// grants the powers of every contract, so a second membership would promote
	// the joiner. A carrier that writes the request and proposal for a member
	// into the set itself, and the member that signs them, pass the
	// filing-side checks of user.adopt and user.carry_join; admission rejects
	// only a request a node carries for itself.
	// why here and not in admission: "in force" reads the clock, and a
	// membership can reach the set after the request.
	// why after the lookup: an approval the set holds is answered again, also
	// once its membership is in force.
	if membershipIn(mod.swarmState, mod.Identity(), r.Joiner, time.Now()) != nil {
		return nil, usermod.ErrNodeAlreadyMember
	}

	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(signer), p.Contract)
	if err != nil {
		return nil, fmt.Errorf("sign the membership: %w", err)
	}
	return []astral.Object{&userapi.ContractSignature{ProposalID: proposalID, Signer: signer, Sig: sig}}, nil
}
