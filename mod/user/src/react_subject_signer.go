package user

import (
	"errors"
	"fmt"

	"github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// signAsFunc signs obj as id with a private key this node holds, and answers
// *cryptomod.ErrKeyNotHeld when it holds none; Module.signHeld in a node.
type signAsFunc func(ctx *astral.Context, id *astral.Identity, obj cryptoapi.SignableTextObject) (*cryptoapi.Signature, error)

// subjectSigner is the SubjectSigner reactor: it signs the contract of a
// proposal as its subject when node filed the ContractRequest the contract
// answers and holds the subject's key, its own or a hosted app's.
//
// why only a request node filed: a contract is never pushed onto node or its
// apps, such as a membership in a swarm it never asked to join.
// why no JoinRequest: the joiner signs its membership in its carry session,
// before it is a member; join decision 1a amends signing rules 1 and 2 for
// joins only.
//
// Design: https://wiki.satforge.dev/doc/orchestrate-contract-signing-through-swarmstate-proposals-gVU0mtp5k9 (signing rule 2)
type subjectSigner struct {
	node      *astral.Identity
	swarmUser func() *astral.Identity
	sign      signAsFunc
}

// react returns the signature of the subject of p's contract, or nothing.
func (s *subjectSigner) react(ctx *astral.Context, v usermod.SwarmView, p *user.SignedContractProposal) ([]astral.Object, error) {
	if p.IsNil() || p.Contract == nil || v.Expelled(p.ProposedBy) || !s.mayAccept(v, p.Contract) {
		return nil, nil
	}
	c := p.Contract
	proposalID, err := astral.ResolveObjectID(p)
	if err != nil {
		return nil, err
	}

	// why by proposal and signer: node keys sign with randomized ECDSA, so a
	// second signature has other bytes and assembles a contract with another
	// ID; the stored one ends the rule, across restarts too.
	if signedBy(v, proposalID, c.Subject) {
		return nil, nil
	}

	sig, err := s.sign(ctx, c.Subject, c)
	switch {
	case errors.Is(err, &cryptomod.ErrKeyNotHeld{}):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("sign proposal %v as %v: %w", proposalID, c.Subject, err)
	}
	return []astral.Object{&user.ContractSignature{ProposalID: proposalID, Signer: c.Subject, Sig: sig}}, nil
}

// mayAccept reports whether c answers a ContractRequest node filed, and names
// as its subject the filer or the identity the request asks for, other than
// the swarm's user.
//
// why not the user: the user key signs only on a controlling node, after the
// user confirms (signing rule 3).
func (s *subjectSigner) mayAccept(v usermod.SwarmView, c *auth.Contract) bool {
	if c.RequestID == nil || c.Subject.IsEqual(s.swarmUser()) {
		return false
	}
	obj, _ := v.Get(c.RequestID)
	r, ok := obj.(*user.SignedContractRequest)
	if !ok || r.IsNil() || !r.FiledBy.IsEqual(s.node) {
		return false
	}
	return c.Subject.IsEqual(r.FiledBy) || c.Subject.IsEqual(r.Identity)
}

// signedBy reports whether v holds a signature of signer on the proposal
// proposalID.
func signedBy(v usermod.SwarmView, proposalID *astral.ObjectID, signer *astral.Identity) bool {
	found := false
	v.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		s, ok := obj.(*user.ContractSignature)
		found = ok && s.ProposalID.IsEqual(proposalID) && s.Signer.IsEqual(signer)
		return !found
	})
	return found
}

// signHeld signs obj as id with a private key in the crypto index of this
// node, and answers *cryptomod.ErrKeyNotHeld for any other key.
//
// why the index only: a key that only a signer binding holds signs through an
// app, maybe after a person confirms, and no reactor pass waits on one.
// note: a failed lookup counts as no key; the next pass looks again.
func (mod *Module) signHeld(ctx *astral.Context, id *astral.Identity, obj cryptoapi.SignableTextObject) (*cryptoapi.Signature, error) {
	key := secp256k1.FromIdentity(id)
	if _, err := mod.Crypto.PrivateKeyID(key); err != nil {
		return nil, &cryptomod.ErrKeyNotHeld{Key: key}
	}
	return mod.Crypto.Sign(ctx, key, obj)
}
