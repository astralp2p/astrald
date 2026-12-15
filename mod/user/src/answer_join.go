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
// why the action decides who answers: its handler allows the user alone, and
// a contract the user signs is the only way to hand the right on.
var joinKind = answerKind{
	action:  joinAction,
	approve: approveJoinRequest,
}

// joinAction returns the action actor needs to approve the join request id.
func joinAction(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject {
	return &user.ApproveJoinAction{Action: auth.NewAction(actor), RequestID: id}
}

// approveJoinRequest returns the user's signatures on the contracts that
// answer the join request req, whose entry ID is id, Membership first: the
// ones the set holds, else new ones the user key signs. It refuses an expelled
// joiner or carrier, a request whose proposals the set lacks, a proposal the
// joiner has not signed, and a new signature on the Membership of a joiner
// whose membership in force the set holds.
//
// why the bodies joinProposals builds: they fix the issuer, the joiner, the
// powers, the expiry and the carrier as proposer, so the user signs what the
// request asks for or declines (join decision 9).
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the user is a second entry and can assemble a second contract.
// why every proposal checked before any signature: a key behind a press never
// signs for a request that cannot end.
// why only a new signature on the Membership is refused for a member: a second
// Membership in force adds nothing and grows the set, and the powers of a
// request for a member would promote it, while the management contracts that
// a signed Membership still owes must be signed. A carrier that writes the
// request and proposals for a member into the set itself, and the member that
// signs them, pass the filing-side checks of user.adopt and user.carry_join;
// admission rejects only a request a node carries for itself.
// note: admission checked the joiner's signature against the contract of the
// proposal, so the set holding it is the check.
// note: a key that a signer binding holds, such as a Coldcard's, signs after
// a press; nothing is written before the op adds the signatures.
func approveJoinRequest(mod *Module, ctx *astral.Context, id *astral.ObjectID, req astral.Object) ([]astral.Object, error) {
	r := req.(*user.SignedJoinRequest)
	if mod.isBanned(r.Joiner) || mod.isBanned(r.Carrier) {
		return nil, user.ErrExpelled
	}

	swarmUser := mod.Identity()
	bodies, err := joinProposals(swarmUser, id, r.JoinRequest)
	if err != nil {
		return nil, err
	}
	type proposal struct {
		id *astral.ObjectID
		p  *user.SignedContractProposal
	}
	var answers []astral.Object
	var unsigned []proposal
	for i, body := range bodies {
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
			answers = append(answers, s)
			continue
		}
		// why here and not in admission: "in force" reads the clock, and a
		// membership can reach the set after the request.
		// why after the lookup: an approval the set holds is answered again,
		// also once its membership is in force.
		if i == 0 && membershipIn(mod.swarmState, r.Joiner, time.Now()) != nil {
			return nil, usermod.ErrNodeAlreadyMember
		}
		unsigned = append(unsigned, proposal{proposalID, p})
	}

	for _, u := range unsigned {
		sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(swarmUser), u.p.Contract)
		if err != nil {
			return nil, fmt.Errorf("sign the contract: %w", err)
		}
		answers = append(answers, &user.ContractSignature{ProposalID: u.id, Signer: swarmUser, Sig: sig})
	}
	return answers, nil
}
