package user

import (
	"fmt"
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// joinSession is the joiner's side of one user.carry_join stream: the join it
// asks for and what the carrier has sent so far.
//
// why no state beyond the stream: the carrier's set records whether this node
// signed, and a later call starts a new session.
type joinSession struct {
	mod     *Module
	carrier *astral.Identity
	// powers are the management actions the join asks for.
	powers []string
	// issuer is the issuer of the carrier's membership, nil until it arrives.
	issuer *astral.Identity
	// request is the ID of the join request the carrier sent, nil until then.
	request *astral.ObjectID
	// signed holds the action of each contract this session signed a proposal
	// of.
	signed []string
	// membership is the joiner's membership the carrier handed over.
	membership *auth.SignedContract
}

// receive reads obj, the next object of the stream, and returns the reply to
// it: the node's signature for a proposal, else nil. The carrier's membership
// comes first; a later membership is the joiner's.
//
// note: an answer to the request, such as a Decline, changes nothing here,
// and the wait goes on.
func (s *joinSession) receive(ctx *astral.Context, obj astral.Object) (astral.Object, error) {
	switch o := obj.(type) {
	case *auth.SignedContract:
		if s.issuer == nil {
			return nil, s.readCarrierMembership(o)
		}
		return nil, s.readMembership(o)
	case *user.SignedJoinRequest:
		id, err := astral.ResolveObjectID(o)
		s.request = id
		return nil, err
	case *user.SignedContractProposal:
		return s.sign(ctx, o)
	}
	return nil, nil
}

// readCarrierMembership records the issuer of mc, the carrier's membership.
// It refuses the join when this node holds its own expulsion by that issuer.
//
// why the signatures: the joiner checks every membership it signs or claims
// against this issuer, so a carrier must not name one it holds no membership
// of.
// why the expulsion: a carrier that lacks the ban, such as a member that
// invites this node (user.adopt), would carry it back into the swarm that
// expelled it, or hand over its old membership.
func (s *joinSession) readCarrierMembership(mc *auth.SignedContract) error {
	if mc.IsNil() || !mc.Subject.IsEqual(s.carrier) || !user.IsMembership(mc.Contract) {
		return usermod.ErrCarrierNotMember
	}
	if err := s.mod.Auth.VerifyContract(mc); err != nil {
		return fmt.Errorf("%w: %w", usermod.ErrCarrierNotMember, err)
	}
	if s.mod.isExpelled(mc.Issuer, s.mod.node.Identity()) {
		return user.ErrExpelled
	}
	s.issuer = mc.Issuer
	return nil
}

// sign returns the signature of this node on the contract p proposes, once it
// is the Membership or the management contract of a power the join asks for,
// and answers the request the carrier sent.
//
// why once per contract: the carrier sends a proposal only while its set lacks
// this node's signature, so a second proposal of one contract in a stream is
// not the carrier's protocol.
func (s *joinSession) sign(ctx *astral.Context, p *user.SignedContractProposal) (astral.Object, error) {
	if p.IsNil() {
		return nil, usermod.ErrMembershipMismatch
	}
	if err := s.check(p.Contract); err != nil {
		return nil, err
	}
	if rid := p.Contract.RequestID; s.request == nil || rid == nil || *rid != *s.request {
		return nil, fmt.Errorf("%w: the proposal answers no request the carrier sent", usermod.ErrMembershipMismatch)
	}
	// note: check admits at least one permit, and the first names the contract.
	action := string(p.Contract.Permits[0].Action)
	if slices.Contains(s.signed, action) {
		return nil, astral.NewErrUnexpectedObject(p)
	}

	sig, err := s.mod.Crypto.Sign(ctx, secp256k1.FromIdentity(s.mod.node.Identity()), p.Contract)
	if err != nil {
		return nil, fmt.Errorf("sign the contract: %w", err)
	}
	s.signed = append(s.signed, action)
	return sig, nil
}

// readMembership records m, the joiner's membership, once it is the
// membership the join asks for, signed by both parties and in force.
//
// why no request check: the carrier hands over a membership in force first,
// which may answer an older request, such as one the user approved while this
// node was offline.
// why the signatures and the expiry here: claim stores the membership before
// it validates it, so a forged or expired one must end the join first.
func (s *joinSession) readMembership(m *auth.SignedContract) error {
	if m.IsNil() {
		return usermod.ErrMembershipMismatch
	}
	if err := s.check(m.Contract); err != nil {
		return err
	}
	if err := s.mod.validateActiveContract(m); err != nil {
		return fmt.Errorf("%w: %w", usermod.ErrMembershipMismatch, err)
	}
	s.membership = m
	return nil
}

// check reports whether c is a contract the join asks for: by the issuer of
// the carrier's membership to this node, the Membership or the management
// contract of a requested power.
func (s *joinSession) check(c *auth.Contract) error {
	switch {
	case c == nil:
		return usermod.ErrMembershipMismatch
	case s.issuer == nil || !c.Issuer.IsEqual(s.issuer):
		return fmt.Errorf("%w: issued by %v, want %v", usermod.ErrMembershipMismatch, c.Issuer, s.issuer)
	case !c.Subject.IsEqual(s.mod.node.Identity()):
		return fmt.Errorf("%w: issued to %v", usermod.ErrMembershipMismatch, c.Subject)
	case user.IsMembership(c):
		return nil
	}
	// why each permit: no code enforces the shape of a management contract, so
	// the joiner reads what it signs.
	if len(c.Permits) == 0 || slices.ContainsFunc(c.Permits, func(p *auth.Permit) bool {
		return p == nil || !slices.Contains(s.powers, string(p.Action))
	}) {
		return fmt.Errorf("%w: neither a Membership nor a requested power", usermod.ErrMembershipMismatch)
	}
	return nil
}
