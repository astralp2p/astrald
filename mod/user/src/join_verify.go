package user

import (
	"fmt"
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// maxCarrierChain is the most contracts a carrier's chain and its membership
// may hold in one user.carry_join stream.
//
// why: the joiner keeps the chain in memory until it ends, and a chain within
// swarmstate.MaxNodeLinks holds far fewer: each node-issued link adds its
// issuer's Membership and ManageSwarmAction contract.
const maxCarrierChain = 64

// joinSession is the joiner's side of one user.carry_join stream: the join it
// asks for and what the carrier has sent so far.
//
// why no state beyond the stream: the carrier's set records whether this node
// signed, and a later call starts a new session.
type joinSession struct {
	mod     *Module
	carrier *astral.Identity
	// user is the swarm's user, the issuer of the root of the carrier's
	// chain; nil until it arrives.
	user *astral.Identity
	// chain is the carrier's chain and its membership, as sent until the
	// chain ends, then in the order a set admits them (endChain).
	chain []*auth.SignedContract
	// chainRead reports whether the chain has ended and rests on user.
	chainRead bool
	// request is the ID of the join request the carrier sent, nil until then.
	request *astral.ObjectID
	// signed reports whether this session signed a proposal.
	signed bool
	// membership is the joiner's membership the carrier handed over.
	membership *auth.SignedContract
}

// receive reads obj, the next object of the stream, and returns the reply to
// it: the node's signature for a proposal, else nil. The carrier's chain and
// its membership come first, each a contract to another node; the chain ends
// with the first object that is not one of them: the join request, or the
// joiner's membership.
//
// note: an answer to the request, such as a Decline, changes nothing here,
// and the wait goes on.
func (s *joinSession) receive(ctx *astral.Context, obj astral.Object) (astral.Object, error) {
	switch o := obj.(type) {
	case *auth.SignedContract:
		if !s.chainRead && !o.IsNil() && !o.Subject.IsEqual(s.mod.node.Identity()) {
			return nil, s.readCarrierLink(o)
		}
		if err := s.endChain(); err != nil {
			return nil, err
		}
		return nil, s.readMembership(o)
	case *user.SignedJoinRequest:
		if err := s.endChain(); err != nil {
			return nil, err
		}
		id, err := astral.ResolveObjectID(o)
		s.request = id
		return nil, err
	case *user.SignedContractProposal:
		return s.sign(ctx, o)
	}
	return nil, nil
}

// readCarrierLink records c, the next contract of the carrier's chain: a
// Membership or a ManageSwarmAction contract whose signatures verify. The
// issuer of the first is the swarm's user; the join is refused when this node
// holds its own expulsion by that user.
//
// why the signatures: the joiner checks every membership it signs or claims
// against this chain, so a carrier must not send a link nobody signed.
// why the expulsion: a carrier that lacks the ban, such as a member that
// invites this node (user.adopt), would carry it back into the swarm that
// expelled it, or hand over its old membership.
func (s *joinSession) readCarrierLink(c *auth.SignedContract) error {
	if !user.IsMembership(c.Contract) && !isManageSwarm(c.Contract) {
		return usermod.ErrCarrierNotMember
	}
	if len(s.chain) >= maxCarrierChain {
		return fmt.Errorf("%w: a chain of more than %d contracts", usermod.ErrCarrierNotMember, maxCarrierChain)
	}
	if err := s.mod.Auth.VerifyContract(c); err != nil {
		return fmt.Errorf("%w: %w", usermod.ErrCarrierNotMember, err)
	}
	if s.user == nil {
		if s.mod.isExpelled(c.Issuer, s.mod.node.Identity()) {
			return user.ErrExpelled
		}
		s.user = c.Issuer
	}
	s.chain = append(s.chain, c)
	return nil
}

// endChain checks the carrier's chain once it has ended: each contract rests
// on the swarm's user through the others (swarmstate.AdmitChain: one root,
// the expiry nesting, MaxNodeLinks), and one of them is a Membership of the
// carrier. It checks once.
func (s *joinSession) endChain() error {
	if s.chainRead {
		return nil
	}
	if s.user == nil {
		return usermod.ErrCarrierNotMember
	}
	admitted, err := swarmstate.AdmitChain(s.user, s.chain)
	if err != nil {
		return fmt.Errorf("%w: %w", usermod.ErrCarrierNotMember, err)
	}
	if !slices.ContainsFunc(admitted, func(sc *auth.SignedContract) bool {
		return sc.Subject.IsEqual(s.carrier) && user.IsMembership(sc.Contract)
	}) {
		return usermod.ErrCarrierNotMember
	}
	s.chain, s.chainRead = admitted, true
	return nil
}

// claimChain returns the chain the claim of the handed-over membership adds
// before it: the carrier's chain when the carrier issued the membership, and
// nil when the user did.
//
// why nil for the user's: a user-issued membership rests on nothing, so the
// claim adds it alone, as before holders issued memberships.
func (s *joinSession) claimChain() []*auth.SignedContract {
	if s.membership == nil || !s.membership.Issuer.IsEqual(s.carrier) {
		return nil
	}
	return s.chain
}

// isManageSwarm reports whether c is a ManageSwarmAction contract.
func isManageSwarm(c *auth.Contract) bool {
	action, ok := user.ManagementOf(c)
	return ok && action == manageSwarmAction
}

// sign returns the signature of this node on the membership p proposes, once
// it is the membership the join asks for and answers the request the carrier
// sent.
//
// why once: the carrier sends a proposal only while its set lacks this node's
// signature, so a second one in a stream is not the carrier's protocol.
func (s *joinSession) sign(ctx *astral.Context, p *user.SignedContractProposal) (astral.Object, error) {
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

// check reports whether c is the membership the join asks for: a Membership
// by which the swarm's user, or the carrier, admits this node. A Membership
// the carrier issues must rest on the user through the carrier's chain
// (c4_chain): the chain holds a Membership and a ManageSwarmAction contract of
// the carrier that last as long, within swarmstate.MaxNodeLinks.
//
// why no other node of the chain: the carrier proposes the membership and
// hands it over, and a holder above it signs nothing for this node.
func (s *joinSession) check(c *auth.Contract) error {
	switch {
	case c == nil:
		return usermod.ErrMembershipMismatch
	case !s.chainRead || (!c.Issuer.IsEqual(s.user) && !c.Issuer.IsEqual(s.carrier)):
		return fmt.Errorf("%w: issued by %v, want %v or the carrier", usermod.ErrMembershipMismatch, c.Issuer, s.user)
	case !c.Subject.IsEqual(s.mod.node.Identity()):
		return fmt.Errorf("%w: issued to %v", usermod.ErrMembershipMismatch, c.Subject)
	case !user.IsMembership(c):
		return fmt.Errorf("%w: not a Membership", usermod.ErrMembershipMismatch)
	}
	if c.Issuer.IsEqual(s.carrier) {
		links := append(slices.Clip(s.chain), &auth.SignedContract{Contract: c})
		if _, err := swarmstate.AdmitChain(s.user, links); err != nil {
			return fmt.Errorf("%w: %w", usermod.ErrMembershipMismatch, err)
		}
	}
	return nil
}
