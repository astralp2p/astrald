package user

import (
	"fmt"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// joinSession is the joiner's side of one user.carry_join stream.
type joinSession struct {
	mod     *Module
	carrier *astral.Identity
	// user is the user of the swarm, nil until the carrier's membership arrives.
	user *astral.Identity
	// link is the manager's membership a manager-admitted carrier sends first.
	link              *auth.SignedContract
	carrierMembership *auth.SignedContract
	request           *astral.ObjectID
	signed            bool
	membership        *auth.SignedContract
}

// receive reads the next object of the stream and returns the reply to it:
// this node's signature for a proposal, else nil.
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

func (s *joinSession) readLink(l *auth.SignedContract) error {
	if !userapi.IsMembership(l.Contract) || len(l.HasClause(userapi.SwarmManagerRole{}.ObjectType())) == 0 {
		return usermod.ErrCarrierNotMember
	}
	if err := s.mod.Auth.VerifyContract(l); err != nil {
		return fmt.Errorf("%w: %w", usermod.ErrCarrierNotMember, err)
	}
	s.link = l
	return nil
}

// readCarrierMembership records the user of the swarm from mc, the carrier's
// membership, or from the link.
// why the expulsion: a carrier that lacks the ban would carry this node back into the swarm that expelled it.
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

// sign returns this node's signature on the membership p proposes, once per
// session, when it answers the request the carrier sent.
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

// readMembership records m, the joiner's membership, once it is valid.
// why no request check: m may answer an older request the user approved while this node was offline.
// why validate here: claim stores the membership before it validates it.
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

// check reports whether c is issued to this node by the user or the carrier.
// note: a carrier without the manager role issues a membership no swarm admits (swarmstate.admitContract).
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
