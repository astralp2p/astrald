package user

import (
	"fmt"
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// subjectSigner is the SubjectSigner reactor: it signs the contract of a
// proposal as its subject when node filed the ContractRequest the contract
// answers, the contract names node as its subject, and the request asks for
// every permit the contract carries. node signs with its own key.
//
// why only the permits of a request node filed: a member never makes node
// accept an action it did not ask for, such as a membership in a swarm node
// never asked to join, nor a permit wider than the one it asked for.
// why no JoinRequest: the joiner signs its membership in its carry session,
// before it is a member; this amends signing rules 1 and 2 for joins only.
//
// note: the design is signing rule 2 of https://wiki.satforge.dev/doc/orchestrate-contract-signing-through-swarmstate-proposals-gVU0mtp5k9
type subjectSigner struct {
	node *astral.Identity
	sign func(ctx *astral.Context, obj cryptoapi.SignableTextObject) (*cryptoapi.Signature, error)
}

// react returns the signature of node on the contract of p, or nothing.
func (s *subjectSigner) react(ctx *astral.Context, v usermod.SwarmView, p *user.SignedContractProposal) ([]astral.Object, error) {
	// why mayAccept first: Expelled scans the set, and most proposals answer
	// requests of other nodes.
	if p.IsNil() || p.Contract == nil || !s.mayAccept(v, p.Contract) || v.Expelled(p.ProposedBy) {
		return nil, nil
	}
	proposalID, err := astral.ResolveObjectID(p)
	if err != nil {
		return nil, err
	}

	// why by proposal and signer: node keys sign with randomized ECDSA, so a
	// second signature has other bytes and assembles a contract with another
	// ID; the stored one ends the rule, across restarts too.
	if signatureOf(v, proposalID, s.node) != nil {
		return nil, nil
	}

	sig, err := s.sign(ctx, p.Contract)
	if err != nil {
		return nil, fmt.Errorf("sign proposal %v as %v: %w", proposalID, s.node, err)
	}
	return []astral.Object{&user.ContractSignature{ProposalID: proposalID, Signer: s.node, Sig: sig}}, nil
}

// mayAccept reports whether c names node as its subject and not as its
// issuer, answers a ContractRequest node filed, and carries only permits the
// request asks for.
//
// why the filer alone: the host signs its app link itself (linkApp), so a
// signature as a hosted app would only let a member's contract to the app
// fulfil the request.
// why not the issuer: one signature of the subject would fill both slots, and
// a node key signs as the issuer only in the approver's batch (signing rule 3).
func (s *subjectSigner) mayAccept(v usermod.SwarmView, c *auth.Contract) bool {
	if c.RequestID == nil || !c.Subject.IsEqual(s.node) || c.Issuer.IsEqual(s.node) {
		return false
	}
	obj, _ := v.Get(c.RequestID)
	r, ok := obj.(*user.SignedContractRequest)
	if !ok || r.IsNil() || !r.FiledBy.IsEqual(s.node) {
		return false
	}
	return asksFor(r.ContractRequest, c.Permits)
}

// asksFor reports whether r asks for every permit in permits, constraints
// included.
//
// why the delegation is left out: the answering node sets the delegation of
// each permit, so the permits of a proposal differ from the request there.
// why the action first: it skips the encoding of the other permits.
func asksFor(r *user.ContractRequest, permits []*auth.Permit) bool {
	return !slices.ContainsFunc(permits, func(p *auth.Permit) bool {
		return p == nil || !slices.ContainsFunc(r.Permits, func(rp *auth.Permit) bool {
			return rp != nil && rp.Action == p.Action && samePermit(rp, p)
		})
	})
}

// samePermit reports whether a and b, with their delegation set to 0,
// resolve to the same object ID.
func samePermit(a, b *auth.Permit) bool {
	x, y := *a, *b
	x.Delegation, y.Delegation = 0, 0
	xID, err := astral.ResolveObjectID(&x)
	if err != nil {
		return false
	}
	yID, err := astral.ResolveObjectID(&y)
	return err == nil && xID.IsEqual(yID)
}

// signedBy reports whether v holds a signature of signer on the proposal
// proposalID.
func signedBy(v swarmstate.View, proposalID *astral.ObjectID, signer *astral.Identity) bool {
	return signatureOf(v, proposalID, signer) != nil
}

// signatureOf returns the first signature of signer on the proposal
// proposalID that v holds, or nil.
func signatureOf(v swarmstate.View, proposalID *astral.ObjectID, signer *astral.Identity) *user.ContractSignature {
	return findEntry(v, func(s *user.ContractSignature) bool {
		return s.ProposalID != nil && s.ProposalID.IsEqual(proposalID) && s.Signer.IsEqual(signer)
	})
}

// signAsNode signs obj with the node key.
// todo: answer.go, answer_contract.go and join_verify.go sign with the node
// key inline; have them call signAsNode.
func (mod *Module) signAsNode(ctx *astral.Context, obj cryptoapi.SignableTextObject) (*cryptoapi.Signature, error) {
	return mod.Crypto.Sign(ctx, secp256k1.FromIdentity(mod.node.Identity()), obj)
}
