package user

import (
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// joinKind approves a join request under ApproveJoinAction with the user's
// signature on the membership that answers it.
//
// why no Approval: the user's signature is the answer, and with the joiner's
// it completes the membership (join decision 2a).
// why the action decides who answers: its handler allows the user and every
// ManageSwarmAction holder other than this node (AuthorizeApproveJoin), and a
// contract the user signs hands the right on.
//
// why the user key by default: the user's signature completes the
// membership, so as=node approves nothing (c7_default).
var joinKind = answerKind{
	action:  joinAction,
	signer:  usermod.AnswerAsUser,
	approve: approveJoinRequest,
}

// joinAction returns the action actor needs to approve the join request id.
func joinAction(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject {
	return &user.ApproveJoinAction{Action: auth.NewAction(actor), RequestID: id}
}

// approveJoinRequest returns the user's signature on the membership that
// answers the join request req, whose entry ID is id: the one the set holds,
// else a new one the user key signs. It refuses an expelled joiner or
// carrier, a request whose proposal the set lacks, a proposal the joiner has
// not signed, and a new signature for a joiner whose membership in force the
// set holds.
//
// why the one body joinProposal builds: it fixes the issuer, the joiner, the
// expiry and the carrier as proposer, so the user signs what the request asks
// for or declines (join decision 9).
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the user is a second entry and can assemble a second membership.
// note: admission checked the joiner's signature against the contract of the
// proposal, so the set holding it is the check.
// note: a key that a signer binding holds, such as a Coldcard's, signs after
// a press; nothing is written before the op adds the signature.
// note: AnswerAs calls it with as=user alone (c7_default), and the user key
// signs.
func approveJoinRequest(mod *Module, ctx *astral.Context, _ usermod.AnswerSigner, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
	r := req.(*user.SignedJoinRequest)
	if mod.isBanned(r.Joiner) || mod.isBanned(r.Carrier) {
		return nil, user.ErrExpelled
	}

	swarmUser := mod.Identity()
	body, err := joinProposal(swarmUser, astral.Time{}, id, r.JoinRequest)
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
	if s := signatureOf(mod.swarmState, proposalID, swarmUser); s != nil {
		return []astral.Object{s}, nil
	}
	// why: one Membership in force per node; a second adds nothing and grows
	// the set (child 9). A carrier that writes the request and proposal for a
	// member into the set itself, and the member that signs them, pass the
	// filing-side checks of user.adopt and user.carry_join; admission rejects
	// only a request a node carries for itself.
	// why here and not in admission: "in force" reads the clock, and a
	// membership can reach the set after the request.
	// why after the lookup: an approval the set holds is answered again, also
	// once its membership is in force.
	if mod.membershipIn(swarmUser, r.Joiner, time.Now()) != nil {
		return nil, usermod.ErrNodeAlreadyMember
	}

	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(swarmUser), p.Contract)
	if err != nil {
		return nil, fmt.Errorf("sign the membership: %w", err)
	}
	return []astral.Object{&user.ContractSignature{ProposalID: proposalID, Signer: swarmUser, Sig: sig}}, nil
}
