package user

import (
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// The caps on the open join requests this node carries, which it checks
// before it files one.
//
// why: user.carry_join needs only a link, and every entry a carrier files
// stays in the set of every member, so the carrier rate-limits what it files
// (decision 2026-11-25).
// why only the requests this node carries: a member may file a join request
// for any joiner, and such requests must not refuse the joiner here.
// note: an expired request stays in the set and counts toward no cap.
const (
	// maxOpenJoinRequestsPerCaller caps the open requests this node carries
	// for one joiner.
	//
	// note: reuse keeps one open request per joiner, so this cap trips only
	// when reuse is bypassed.
	maxOpenJoinRequestsPerCaller = 4
	// maxOpenJoinRequestsPerCarrier caps the open requests this node carries.
	maxOpenJoinRequestsPerCarrier = 64
)

// openJoinRequest returns the open join request this node carries for joiner,
// else files a new one unless a cap refuses it.
//
// why reuse: the joiner calls again after a restart of either node, and a
// request filed per call would only grow the set.
func (mod *Module) openJoinRequest(ctx *astral.Context, joiner *astral.Identity) (*user.SignedJoinRequest, error) {
	carrier := mod.node.Identity()
	var found *user.SignedJoinRequest
	perCaller, perCarrier := 0, 0
	mod.swarmState.EachRequest(time.Now(), func(_ *astral.ObjectID, status user.RequestStatus, obj astral.Object) bool {
		r, ok := obj.(*user.SignedJoinRequest)
		if !ok || status != user.RequestOpen || !r.Carrier.IsEqual(carrier) {
			return true
		}
		perCarrier++
		if r.Joiner.IsEqual(joiner) {
			perCaller++
			if found == nil {
				found = r
			}
		}
		return true
	})

	switch {
	case found != nil:
		return found, nil
	case perCaller >= maxOpenJoinRequestsPerCaller, perCarrier >= maxOpenJoinRequestsPerCarrier:
		return nil, usermod.ErrTooManyJoinRequests
	}
	return mod.fileJoinRequest(ctx, joiner)
}

// fileJoinRequest files a join request this node carries for joiner. It is
// filed now and open for user.RequestTimeout.
func (mod *Module) fileJoinRequest(ctx *astral.Context, joiner *astral.Identity) (*user.SignedJoinRequest, error) {
	now := astral.Now()
	r := &user.JoinRequest{
		Joiner:  joiner,
		Carrier: mod.node.Identity(),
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
// files. The swarm's user issues the membership, or this node, bounded by
// adoption, when adoption is the record of a user.adopt call on the
// node-key path for the joiner of r (c4_rolepath).
//
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the same proposal is a second entry.
func (mod *Module) proposeJoin(ctx *astral.Context, r *user.SignedJoinRequest, adoption *pendingAdoption) (*user.SignedContractProposal, error) {
	id, err := astral.ResolveObjectID(r)
	if err != nil {
		return nil, err
	}
	issuer, bound := mod.Identity(), astral.Time{}
	if adoption != nil {
		issuer, bound = mod.node.Identity(), adoption.bound
	}
	body, err := joinProposal(issuer, bound, id, r.JoinRequest)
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
// whose entry ID is id, with issuer as the issuer: the Membership by which
// issuer admits the joiner, until JoinMembershipExpiry of r and bound, and
// the carrier of r proposes it. issuer is the swarm's user, with no bound, or
// the carrier on the node-key path of user.adopt, with the end of its own
// Membership and ManageSwarmAction contract as the bound. It reads no clock,
// so every node builds the same body for r, issuer and bound.
//
// why one body: the joiner and the issuer sign the same contract at
// different times and on different nodes, and the approver checks the
// proposal against this body.
// why a bound for a node only: a node issues nothing that outlives its own
// power (c9_end), and the user key holds no membership.
func joinProposal(issuer *astral.Identity, bound astral.Time, id *astral.ObjectID, r *user.JoinRequest) (*user.ContractProposal, error) {
	expiry := user.JoinMembershipExpiry(r, usermod.DefaultContractValidity, bound)
	c, err := user.NewMembershipUntil(issuer, r.Joiner, id, expiry)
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

// membershipIn returns the Membership to id in SwarmState
// (swarmstate.Memberships) that is in force at now and expires last among
// those whose issuer chain counts at now: the user issued it, or a
// ManageSwarmAction holder whose own contracts count within
// swarmstate.MaxNodeLinks node-issued links (issuedUntil), or nil.
//
// note: it reads no ban on id; each caller checks the ban on id first. The
// bans on the issuers above id it reads (countsUntil).
func (mod *Module) membershipIn(swarmUser, id *astral.Identity, now time.Time) (found *auth.SignedContract) {
	if swarmUser.IsZero() || id.IsZero() {
		return nil
	}
	for _, sc := range swarmstate.Memberships(mod.swarmState, swarmUser, id) {
		if !mod.issuedUntil(swarmUser, sc, now, swarmstate.MaxNodeLinks).Time().After(now) {
			continue
		}
		if found == nil || sc.ExpiresAt.Time().After(found.ExpiresAt.Time()) {
			found = sc
		}
	}
	return found
}
