package user

import (
	"fmt"
	"slices"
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
	// note: reuse keeps one open request per joiner and set of powers, and
	// there are four sets, so this cap trips only when reuse is bypassed.
	maxOpenJoinRequestsPerCaller = 4
	// maxOpenJoinRequestsPerCarrier caps the open requests this node carries.
	maxOpenJoinRequestsPerCarrier = 64
)

// openJoinRequest returns the open join request this node carries for joiner
// that asks for powers, else files a new one unless a cap refuses it.
//
// why reuse: the joiner calls again after a restart of either node, and a
// request filed per call would only grow the set.
// why the powers: a request names what the user is asked to issue, so a call
// for other powers is another request.
func (mod *Module) openJoinRequest(ctx *astral.Context, joiner *astral.Identity, powers []string) (*user.SignedJoinRequest, error) {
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
			if found == nil && asksPowers(r.JoinRequest, powers) {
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
	return mod.fileJoinRequest(ctx, joiner, powers)
}

// asksPowers reports whether r asks for exactly powers, in the order
// parsePowers gives.
func asksPowers(r *user.JoinRequest, powers []string) bool {
	return slices.EqualFunc(r.Powers, powers, func(a astral.String8, b string) bool { return string(a) == b })
}

// fileJoinRequest files a join request this node carries for joiner, asking
// for powers. It is filed now and open for user.RequestTimeout.
func (mod *Module) fileJoinRequest(ctx *astral.Context, joiner *astral.Identity, powers []string) (*user.SignedJoinRequest, error) {
	r := user.NewJoinRequest(joiner, mod.node.Identity(), powers)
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

// proposeJoin returns the proposals of the contracts that answer the join
// request r, Membership first: the ones SwarmState holds, else new ones this
// node signs and files.
//
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the same proposal is a second entry.
func (mod *Module) proposeJoin(ctx *astral.Context, r *user.SignedJoinRequest) ([]*user.SignedContractProposal, error) {
	id, err := astral.ResolveObjectID(r)
	if err != nil {
		return nil, err
	}
	bodies, err := joinProposals(mod.Identity(), id, r.JoinRequest)
	if err != nil {
		return nil, err
	}

	proposals := make([]*user.SignedContractProposal, 0, len(bodies))
	for _, body := range bodies {
		p := proposalIn(mod.swarmState, body)
		if p == nil {
			sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(body.ProposedBy), body)
			if err != nil {
				return nil, fmt.Errorf("sign the join proposal: %w", err)
			}
			p = &user.SignedContractProposal{ContractProposal: body, ProposedBySig: sig}
			if _, err := mod.swarmState.Add(ctx, p); err != nil {
				return nil, fmt.Errorf("file the join proposal: %w", err)
			}
		}
		proposals = append(proposals, p)
	}
	return proposals, nil
}

// joinProposals returns the proposals that answer the join request r, whose
// entry ID is id, in the swarm of swarmUser: the Membership by which
// swarmUser admits the joiner, then the management contract of each power r
// asks for, all until JoinMembershipExpiry of r, and the carrier of r proposes
// them. It reads no clock, so every node builds the same bodies for r, and it
// refuses a request that asks for something other than powers.
//
// why one set of bodies: the joiner and the user sign the same contracts at
// different times and on different nodes, and the approver checks the
// proposals against these bodies.
// why one expiry: a management contract may not outlast the Membership of its
// subject (SwarmState admission).
func joinProposals(swarmUser *astral.Identity, id *astral.ObjectID, r *user.JoinRequest) ([]*user.ContractProposal, error) {
	if !r.ValidPowers() {
		return nil, usermod.ErrInvalidPowers
	}
	// why no issuer bound: the user key issues the contracts and holds no
	// membership itself.
	expiry := user.JoinMembershipExpiry(r, usermod.DefaultContractValidity, astral.Time{})
	m, err := user.NewMembershipUntil(swarmUser, r.Joiner, id, expiry)
	if err != nil {
		return nil, err
	}
	contracts := []*auth.Contract{m}
	for _, p := range r.Powers {
		action, _ := user.PowerAction(string(p))
		c, err := user.NewManagementContract(swarmUser, r.Joiner, action, expiry)
		if err != nil {
			return nil, err
		}
		c.RequestID = id
		contracts = append(contracts, c)
	}

	bodies := make([]*user.ContractProposal, len(contracts))
	for i, c := range contracts {
		bodies[i] = &user.ContractProposal{Contract: c, ProposedBy: r.Carrier}
	}
	return bodies, nil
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
		if !ok || sc.IsNil() || !sc.Subject.IsEqual(id) || !user.IsMembership(sc.Contract) {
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
