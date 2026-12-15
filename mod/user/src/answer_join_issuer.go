package user

import (
	"fmt"
	"sync"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// pendingAdoption is the record a user.adopt call on the node-key path keeps
// in memory for its joiner while the call runs (c4_rolepath, c4_origin). Only
// it makes user.carry_join propose this node as the issuer of the joiner's
// Membership: a join the joiner starts itself, or that another member
// carries, gets a Membership from the user.
//
// why in memory: the call of the node or its manager is the approval, and
// a restart ends the call; the caller calls user.adopt again.
type pendingAdoption struct {
	// chain is the ManageSwarmAction contract of this node that counts
	// longest, after the contracts it rests on, root first
	// (swarmstate.ChainOf). user.carry_join sends it with this node's own
	// chain, so the joiner checks the Membership this node issues.
	chain []*auth.SignedContract
	// bound is the latest expiry of the Membership this node proposes: the
	// end of its own Membership and ManageSwarmAction contract when the call
	// started (manageSwarmUntil; c9_end).
	bound astral.Time
}

// adoptionSet holds the pending adoptions of the running user.adopt calls, by
// joiner.
type adoptionSet struct {
	mu       sync.Mutex
	byJoiner map[string]*pendingAdoption
}

// add records p for joiner and returns the func that removes it, unless a
// later call for joiner has replaced it by then.
//
// why the later call wins: it still runs when the earlier one returns, and
// the joiner signs the proposal of the call that carries it.
func (s *adoptionSet) add(joiner *astral.Identity, p *pendingAdoption) (remove func()) {
	k := joiner.String()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byJoiner == nil {
		s.byJoiner = map[string]*pendingAdoption{}
	}
	s.byJoiner[k] = p
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.byJoiner[k] == p {
			delete(s.byJoiner, k)
		}
	}
}

// get returns the pending adoption of joiner, or nil.
func (s *adoptionSet) get(joiner *astral.Identity) *pendingAdoption {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byJoiner[joiner.String()]
}

// newPendingAdoption returns the record of an adoption on the node-key path:
// the ManageSwarmAction contract of this node that counts longest, with its
// chain, and the end of this node's power. It answers usermod.ErrNoPower when
// this node holds no ManageSwarmAction.
//
// why the contract that counts longest: its end is the bound
// (manageSwarmUntil), so the chain the joiner reads holds a ManageSwarmAction
// contract and a Membership of this node, its anchor, that last as long as
// the proposal (swarmstate.AdmitChain).
func (mod *Module) newPendingAdoption() (*pendingAdoption, error) {
	swarmUser, self, now := mod.Identity(), mod.node.Identity(), mod.now()
	bound := mod.manageSwarmUntil()
	if !bound.Time().After(now) {
		return nil, usermod.ErrNoPower
	}
	var ms *auth.SignedContract
	var until astral.Time
	for _, c := range mod.contractsOf(swarmUser, self, manageSwarmAction) {
		if u := mod.countsUntil(swarmUser, c, now, swarmstate.MaxNodeLinks); u.Time().After(until.Time()) {
			ms, until = c, u
		}
	}
	if ms == nil {
		return nil, usermod.ErrNoPower
	}
	chain := swarmstate.ChainOf(mod.swarmState, swarmUser, ms)
	if chain == nil {
		return nil, fmt.Errorf("%w: the ManageSwarmAction contract rests on nothing", usermod.ErrNoPower)
	}
	return &pendingAdoption{chain: append(chain, ms), bound: bound}, nil
}

// approveAsIssuer signs, with the node key as its issuer, the Membership this
// node proposed for joiner in the open join request it carries, once joiner
// has signed it (signJoinAsIssuer). It returns when the request has its
// result or ctx ends.
//
// note: the outcome and any expiry reach the caller through the target's
// Join, as in approveJoin, so the result of SwarmAwait is dropped.
func (mod *Module) approveAsIssuer(ctx *astral.Context, joiner *astral.Identity) {
	id := mod.awaitJoinRequest(ctx, joiner)
	if id == nil {
		return
	}
	_, _ = mod.SwarmAwait(ctx, id, func(answer astral.Object) {
		s, ok := answer.(*user.ContractSignature)
		if !ok || !s.Signer.IsEqual(joiner) {
			return
		}
		_, err := mod.signJoinAsIssuer(ctx, id)
		switch {
		case usermod.IsNotYetAnswerable(err):
			// note: the joiner signed another proposal of the request, such as
			// the user's of an earlier call.
		case err != nil:
			mod.log.Error("adopt %v: sign the membership of the request %v as its issuer: %v", joiner, id, err)
		}
	})
}

// signJoinAsIssuer adds, and returns, this node's signature as the issuer on
// the Membership it proposed for the join request id, which it carries: a
// contract from this node to the joiner of the request, which the joiner has
// signed. A signature the set holds is returned as stored. It refuses a
// request this node does not carry, an expired request, a request filed in
// the future, an expelled joiner or carrier, a proposal the set lacks or the
// joiner has not signed, a joiner whose Membership in force the set holds,
// and, with usermod.ErrNoPower, a node that holds no ManageSwarmAction or a
// contract that outlives this node's Membership or ManageSwarmAction
// contract (c9_end).
//
// why never through AnswerAs: the call of the node or its manager on
// user.adopt is the approval, and only its record names the joiner
// (c4_rolepath); an answer with as=node approves no join (c7_default).
// why the recorded proposal and not the body of today's bound: a renewal of
// this node's contracts between the proposal and the joiner's signature moves
// the bound, and the joiner signed the recorded body.
// why under answerMu: the lookup, the signing and the adding are one step, as
// in answerRequest, so two calls add one signature.
// note: the order of the checks after the lookup is approveJoinRequest's.
func (mod *Module) signJoinAsIssuer(ctx *astral.Context, id *astral.ObjectID) (*user.ContractSignature, error) {
	mod.answerMu.Lock()
	defer mod.answerMu.Unlock()

	self := mod.node.Identity()
	obj, _ := mod.swarmState.Get(id)
	r, ok := obj.(*user.SignedJoinRequest)
	now := time.Now()
	switch {
	case !ok || r.IsNil() || !r.Carrier.IsEqual(self):
		return nil, swarmstate.ErrNoRequest
	case !now.Before(r.Timeout.Time()):
		return nil, usermod.ErrRequestExpired
	case now.Before(r.FiledAt.Time()):
		return nil, usermod.ErrRequestFromFuture
	case mod.isBanned(r.Joiner) || mod.isBanned(r.Carrier):
		return nil, user.ErrExpelled
	}

	p, proposalID, err := mod.issuerProposal(id, r.Joiner)
	if err != nil {
		return nil, err
	}
	if s := signatureOf(mod.swarmState, proposalID, self); s != nil {
		return s, nil
	}
	if bound := mod.manageSwarmUntil(); !bound.Time().After(now) || p.Contract.ExpiresAt.Time().After(bound.Time()) {
		return nil, usermod.ErrNoPower
	}
	if mod.membershipIn(mod.Identity(), r.Joiner, now) != nil {
		return nil, usermod.ErrNodeAlreadyMember
	}

	sig, err := mod.signAsNode(ctx, p.Contract)
	if err != nil {
		return nil, fmt.Errorf("sign the membership: %w", err)
	}
	s := &user.ContractSignature{ProposalID: proposalID, Signer: self, Sig: sig}
	if _, err := mod.swarmState.Add(ctx, s); err != nil {
		return nil, err
	}
	return s, nil
}

// issuerProposal returns the first proposal this node filed for the join
// request id of a Membership from this node to joiner that joiner has signed,
// and its entry ID. It answers usermod.ErrNoJoinProposal when the set holds
// no such proposal, and usermod.ErrJoinerNotSigned when joiner signed none.
//
// note: only this node signs a proposal that names it as proposer, so the set
// holds only the bodies proposeJoin built.
func (mod *Module) issuerProposal(id *astral.ObjectID, joiner *astral.Identity) (*user.SignedContractProposal, *astral.ObjectID, error) {
	self := mod.node.Identity()
	err := usermod.ErrNoJoinProposal
	var found *user.SignedContractProposal
	var foundID *astral.ObjectID
	mod.swarmState.Each(func(pid *astral.ObjectID, obj astral.Object) bool {
		p, ok := obj.(*user.SignedContractProposal)
		if !ok || p.IsNil() || !p.ProposedBy.IsEqual(self) || p.Contract == nil {
			return true
		}
		c := p.Contract
		if !c.Issuer.IsEqual(self) || !c.Subject.IsEqual(joiner) || !user.IsMembership(c) ||
			c.RequestID == nil || !c.RequestID.IsEqual(id) {
			return true
		}
		if !signedBy(mod.swarmState, pid, joiner) {
			err = usermod.ErrJoinerNotSigned
			return true
		}
		found, foundID, err = p, pid, nil
		return false
	})
	return found, foundID, err
}
