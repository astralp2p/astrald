package user

import (
	"errors"
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// The caps on the open join requests in SwarmState, which a carrier checks
// before it files one.
//
// why: user.carry_join needs only a link, and every entry a carrier files
// stays in the set of every member, so the carrier rate-limits what it files
// (decision 2026-11-25).
// note: an expired request stays in the set and counts toward no cap.
const (
	// maxOpenJoinRequestsPerCaller caps the open requests of one joiner, by
	// any carrier.
	maxOpenJoinRequestsPerCaller = 4
	// maxOpenJoinRequestsPerCarrier caps the open requests this node carries.
	maxOpenJoinRequestsPerCarrier = 64
)

var (
	// ErrAlreadyMember answers user.carry_join for a caller that is a member
	// of the swarm and whose membership SwarmState does not hold.
	ErrAlreadyMember = errors.New("caller is already a swarm member")
	// ErrTooManyJoinRequests answers user.carry_join when a new join request
	// would pass a cap on the open join requests.
	ErrTooManyJoinRequests = errors.New("too many open join requests")
)

// openJoinRequest returns the open join request this node carries for joiner
// at tier, else files a new one unless a cap refuses it.
//
// why reuse: the joiner calls again after a restart of either node, and a
// request filed per call would only grow the set.
func (mod *Module) openJoinRequest(ctx *astral.Context, joiner *astral.Identity, tier user.Tier) (*user.SignedJoinRequest, error) {
	carrier := mod.node.Identity()
	var found *user.SignedJoinRequest
	perCaller, perCarrier := 0, 0
	swarmstate.EachRequest(mod.swarmState, time.Now(), func(_ *astral.ObjectID, status user.RequestStatus, obj astral.Object) bool {
		r, ok := obj.(*user.SignedJoinRequest)
		if !ok || status != user.RequestOpen {
			return true
		}
		ours := r.Carrier.IsEqual(carrier)
		if ours {
			perCarrier++
		}
		if r.Joiner.IsEqual(joiner) {
			perCaller++
			if ours && r.Tier == tier && found == nil {
				found = r
			}
		}
		return true
	})

	switch {
	case found != nil:
		return found, nil
	case perCaller >= maxOpenJoinRequestsPerCaller, perCarrier >= maxOpenJoinRequestsPerCarrier:
		return nil, ErrTooManyJoinRequests
	}
	return mod.fileJoinRequest(ctx, joiner, tier)
}

// fileJoinRequest files a join request this node carries for joiner at tier.
// It is filed now and open for user.RequestTimeout.
func (mod *Module) fileJoinRequest(ctx *astral.Context, joiner *astral.Identity, tier user.Tier) (*user.SignedJoinRequest, error) {
	now := astral.Now()
	r := &user.JoinRequest{
		Joiner:  joiner,
		Carrier: mod.node.Identity(),
		Tier:    tier,
		FiledAt: now,
		Timeout: user.RequestDeadline(now),
	}
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(r.Carrier), r)
	if err != nil {
		return nil, fmt.Errorf("sign the join request: %w", err)
	}

	signed := &user.SignedJoinRequest{JoinRequest: r, CarrierSig: sig}
	if _, err := mod.swarmState.Add(ctx, signed); err != nil {
		return nil, fmt.Errorf("file the join request: %w", err)
	}
	return signed, nil
}

// proposeJoin returns the proposal of the membership that answers the join
// request r: the one SwarmState holds, else a new one this node signs and
// files.
//
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the same proposal is a second entry.
func (mod *Module) proposeJoin(ctx *astral.Context, r *user.SignedJoinRequest) (*user.SignedContractProposal, error) {
	id, err := astral.ResolveObjectID(r)
	if err != nil {
		return nil, err
	}
	body, err := joinProposal(mod.Identity(), id, r.JoinRequest)
	if err != nil {
		return nil, err
	}
	if p := proposalIn(mod.swarmState, body); p != nil {
		return p, nil
	}

	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(body.ProposedBy), body)
	if err != nil {
		return nil, fmt.Errorf("sign the join proposal: %w", err)
	}
	p := &user.SignedContractProposal{ContractProposal: body, ProposedBySig: sig}
	if _, err := mod.swarmState.Add(ctx, p); err != nil {
		return nil, fmt.Errorf("file the join proposal: %w", err)
	}
	return p, nil
}

// joinProposal returns the one proposal that answers the join request r,
// whose entry ID is id, in the swarm of swarmUser: swarmUser admits the
// joiner at the tier r asks for and nothing else, until JoinMembershipExpiry
// of r, and the carrier of r proposes it. It reads no clock, so every node
// builds the same body for r.
//
// why one body: the joiner and the user sign the same contract at different
// times and on different nodes, and the approver checks the proposal against
// this body.
func joinProposal(swarmUser *astral.Identity, id *astral.ObjectID, r *user.JoinRequest) (*user.ContractProposal, error) {
	// why no issuer bound: the user key issues the membership and holds no
	// membership itself.
	expiry := user.JoinMembershipExpiry(r, usermod.DefaultContractValidity, astral.Time{})
	c, err := user.NewMembershipUntil(swarmUser, r.Joiner, r.Tier, id, expiry)
	if err != nil {
		return nil, err
	}
	return &user.ContractProposal{Contract: c, ProposedBy: r.Carrier}, nil
}

// proposalIn returns the entry of set that proposes body, or nil.
func proposalIn(set swarmstate.View, body *user.ContractProposal) (found *user.SignedContractProposal) {
	want, err := astral.ResolveObjectID(body)
	if err != nil {
		return nil
	}
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		p, ok := obj.(*user.SignedContractProposal)
		// why the proposer first: it skips the hash of every other proposal.
		if !ok || p.IsNil() || !p.ProposedBy.IsEqual(body.ProposedBy) {
			return true
		}
		if id, err := astral.ResolveObjectID(p.ContractProposal); err == nil && *id == *want {
			found = p
		}
		return found == nil
	})
	return found
}

// membershipIn returns the membership of id in set that is in force at now
// and expires last, or nil.
func membershipIn(set swarmstate.View, id *astral.Identity, now time.Time) (found *auth.SignedContract) {
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		if !ok || sc.IsNil() || !sc.Subject.IsEqual(id) || !isMembership(sc.Contract) {
			return true
		}
		expires := sc.ExpiresAt.Time()
		if now.Before(expires) && (found == nil || expires.After(found.ExpiresAt.Time())) {
			found = sc
		}
		return true
	})
	return found
}
