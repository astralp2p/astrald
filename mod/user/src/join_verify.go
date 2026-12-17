package user

import (
	"fmt"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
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
	// user is the user of the swarm, nil until the carrier's membership
	// arrives: the issuer of that membership, or of the issuer link.
	user *astral.Identity
	// link is the membership of the issuer of the carrier's membership, which a
	// node-admitted carrier sends first; nil for any other carrier.
	link *auth.SignedContract
	// carrierMembership is the carrier's membership, nil until it arrives.
	carrierMembership *auth.SignedContract
	// request is the ID of the join request the carrier sent, nil until then.
	request *astral.ObjectID
	// signed reports whether this session signed a proposal.
	signed bool
	// membership is the joiner's membership the carrier handed over.
	membership *auth.SignedContract
}

// receive reads obj, the next object of the stream, and returns the reply to
// it: the node's signature for a proposal, else nil. The carrier's membership
// comes first, after the issuer link when the carrier is node-admitted; a later
// membership is the joiner's.
//
// note: an answer to the request, such as a Decline, changes nothing here,
// and the wait goes on.
func (s *joinSession) receive(ctx *astral.Context, obj astral.Object) (astral.Object, error) {
	switch o := obj.(type) {
	case *auth.SignedContract:
		switch {
		case s.user != nil:
			return nil, s.readMembership(o)
		case s.link == nil && !o.IsNil() && !o.Subject.IsEqual(s.carrier):
			return nil, s.readLink(o)
		}
		return nil, s.readCarrierMembership(o)
	case *userapi.SignedJoinRequest:
		id, err := astral.ResolveObjectID(o)
		s.request = id
		return nil, err
	case *userapi.SignedContractProposal:
		return s.sign(ctx, o)
	}
	return nil, nil
}

// readLink records l, the membership of the issuer of the carrier's membership
// that a node-admitted carrier sends first, once it is a user-issued
// membership with the manage_swarm power.
//
// why: the issuer of the carrier's membership is a manager node, and only its
// own membership by the user roots the carrier's in the swarm.
func (s *joinSession) readLink(l *auth.SignedContract) error {
	if !userapi.IsMembership(l.Contract) || len(l.HasClause(userapi.ManageSwarmAction{}.ObjectType())) == 0 {
		return usermod.ErrCarrierNotMember
	}
	if err := s.mod.Auth.VerifyContract(l); err != nil {
		return fmt.Errorf("%w: %w", usermod.ErrCarrierNotMember, err)
	}
	s.link = l
	return nil
}

// readCarrierMembership records the user of the swarm, the issuer of mc, the
// carrier's membership, or of the link when one came first. It refuses the
// join when this node holds its own expulsion by that user.
//
// why the signatures: the joiner checks every membership it signs or claims
// against this user, so a carrier must not name one it holds no membership
// of.
// why the expulsion: a carrier that lacks the ban, such as a member that
// invites this node (user.adopt), would carry it back into the swarm that
// expelled it, or hand over its old membership.
func (s *joinSession) readCarrierMembership(mc *auth.SignedContract) error {
	if mc.IsNil() || !mc.Subject.IsEqual(s.carrier) || !userapi.IsMembership(mc.Contract) {
		return usermod.ErrCarrierNotMember
	}
	if err := s.mod.Auth.VerifyContract(mc); err != nil {
		return fmt.Errorf("%w: %w", usermod.ErrCarrierNotMember, err)
	}
	swarmUser := mc.Issuer
	if s.link != nil {
		if !mc.Issuer.IsEqual(s.link.Subject) {
			return usermod.ErrCarrierNotMember
		}
		swarmUser = s.link.Issuer
	}
	if s.mod.isExpelled(swarmUser, s.mod.node.Identity()) {
		return userapi.ErrExpelled
	}
	s.user = swarmUser
	s.carrierMembership = mc
	return nil
}

// sign returns the signature of this node on the membership p proposes, once
// it is the membership the join asks for and answers the request the carrier
// sent.
//
// why once: the carrier sends a proposal only while its set lacks this node's
// signature, so a second one in a stream is not the carrier's protocol.
func (s *joinSession) sign(ctx *astral.Context, p *userapi.SignedContractProposal) (astral.Object, error) {
	switch {
	case s.signed:
		return nil, astral.NewErrUnexpectedObject(p)
	case p.IsNil():
		return nil, usermod.ErrMembershipMismatch
	}
	if err := s.check(p.Contract); err != nil {
		return nil, err
	}
	if rid := p.Contract.RequestID; s.request == nil || rid == nil || *rid != *s.request {
		return nil, fmt.Errorf("%w: the proposal answers no request the carrier sent", usermod.ErrMembershipMismatch)
	}

	sig, err := s.mod.Crypto.Sign(ctx, secp256k1.FromIdentity(s.mod.node.Identity()), p.Contract)
	if err != nil {
		return nil, fmt.Errorf("sign the membership: %w", err)
	}
	s.signed = true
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

// check reports whether c is issued to this node by the user of the swarm or
// by the carrier.
//
// why the carrier: a manager node issues the membership of a node it admits.
// note: it reads no permit; what a permit grants is for the auth walk to decide.
// note: a carrier that holds no manage_swarm power issues a membership no
// swarm admits (swarmstate.admitContract).
func (s *joinSession) check(c *auth.Contract) error {
	switch {
	case c == nil:
		return usermod.ErrMembershipMismatch
	case s.user == nil || !c.Issuer.IsEqual(s.user) && !c.Issuer.IsEqual(s.carrier):
		return fmt.Errorf("%w: issued by %v, want %v or %v", usermod.ErrMembershipMismatch, c.Issuer, s.user, s.carrier)
	case !c.Subject.IsEqual(s.mod.node.Identity()):
		return fmt.Errorf("%w: issued to %v", usermod.ErrMembershipMismatch, c.Subject)
	}
	return nil
}
