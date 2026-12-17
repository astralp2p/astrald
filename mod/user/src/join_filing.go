package user

import (
	"fmt"
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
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
	// note: reuse keeps one open request per set of powers, so this cap trips
	// only when reuse is bypassed.
	maxOpenJoinRequestsPerCaller = 4
	// maxOpenJoinRequestsPerCarrier caps the open requests this node carries.
	maxOpenJoinRequestsPerCarrier = 64
)

// openJoinRequest returns the open join request this node carries for joiner
// for powers, else files a new one unless a cap refuses it.
//
// why reuse: the joiner calls again after a restart of either node, and a
// request filed per call would only grow the set.
func (mod *Module) openJoinRequest(ctx *astral.Context, joiner *astral.Identity, powers string) (*userapi.SignedJoinRequest, error) {
	carrier := mod.node.Identity()
	var found *userapi.SignedJoinRequest
	perCaller, perCarrier := 0, 0
	mod.swarmState.EachRequest(time.Now(), func(_ *astral.ObjectID, status userapi.RequestStatus, obj astral.Object) bool {
		r, ok := obj.(*userapi.SignedJoinRequest)
		if !ok || status != userapi.RequestOpen || !r.Carrier.IsEqual(carrier) {
			return true
		}
		perCarrier++
		if r.Joiner.IsEqual(joiner) {
			perCaller++
			if string(r.Powers) == powers && found == nil {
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

// fileJoinRequest files a join request this node carries for joiner for
// powers. It is filed now and open for user.RequestTimeout.
func (mod *Module) fileJoinRequest(ctx *astral.Context, joiner *astral.Identity, powers string) (*userapi.SignedJoinRequest, error) {
	r := userapi.NewJoinRequest(joiner, mod.node.Identity(), powers)
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(r.Carrier), r)
	if err != nil {
		return nil, fmt.Errorf("sign the join request: %w", err)
	}

	signed := &userapi.SignedJoinRequest{JoinRequest: r, CarrierSig: sig}
	if _, err := mod.swarmState.Add(ctx, signed); err != nil {
		return nil, fmt.Errorf("file the join request: %w", err)
	}
	return signed, nil
}

// proposeJoin returns the proposal of the membership that answers the join
// request r: the one SwarmState holds, else a new one this node signs and
// files. This node is the issuer when it holds the manage_swarm power and r
// asks for no power or manage_user_data alone, else the user is.
//
// why the lookup: an ASN.1 signature is randomized, so a second signature of
// the same proposal is a second entry.
// why the issuer is picked here: the joiner signs the body before anyone
// approves it, so the body names who approves.
func (mod *Module) proposeJoin(ctx *astral.Context, r *userapi.SignedJoinRequest) (*userapi.SignedContractProposal, error) {
	id, err := astral.ResolveObjectID(r)
	if err != nil {
		return nil, err
	}
	words, err := userapi.ParsePowers(string(r.Powers))
	if err != nil {
		return nil, err
	}
	issuer := mod.Identity()
	node := mod.node.Identity()
	if (len(words) == 0 || slices.Equal(words, []string{userapi.ManageUserDataAction{}.PermitWord()})) &&
		mod.Auth.Authorize(ctx, &userapi.ManageSwarmAction{Action: auth.NewAction(node)}) {
		issuer = node
	}
	body, err := joinProposal(issuer, id, r.JoinRequest)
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
	p := &userapi.SignedContractProposal{ContractProposal: body, ProposedBySig: sig}
	if _, err := mod.swarmState.Add(ctx, p); err != nil {
		return nil, fmt.Errorf("file the join proposal: %w", err)
	}
	return p, nil
}

// joinProposal returns the one proposal that answers the join request r,
// whose entry ID is id: issuer admits the joiner with the powers r asks for and
// nothing else, until JoinMembershipExpiry of r, and the carrier of r proposes
// it. It reads no clock, so every node builds the same body for r.
//
// why one body: the joiner and the issuer sign the same contract at different
// times and on different nodes, and the approver checks the proposal against
// this body.
func joinProposal(issuer *astral.Identity, id *astral.ObjectID, r *userapi.JoinRequest) (*userapi.ContractProposal, error) {
	words, err := userapi.ParsePowers(string(r.Powers))
	if err != nil {
		return nil, err
	}
	actions := make([]string, len(words))
	for i, w := range words {
		actions[i], _ = userapi.PowerAction(w)
	}
	// why no issuer bound: the user key holds no membership, and a node that
	// issues one keeps the default expiry; readers check the issuer's own
	// membership is in force.
	expiry := userapi.JoinMembershipExpiry(r, usermod.DefaultContractValidity, astral.Time{})
	c, err := userapi.NewMembership(issuer, r.Joiner, id, expiry, actions...)
	if err != nil {
		return nil, err
	}
	return &userapi.ContractProposal{Contract: c, ProposedBy: r.Carrier}, nil
}

// proposalIn returns the entry of set that proposes body, or nil.
func proposalIn(set swarmstate.View, body *userapi.ContractProposal) (found *userapi.SignedContractProposal) {
	want, err := astral.ResolveObjectID(body)
	if err != nil {
		return nil
	}
	set.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		p, ok := obj.(*userapi.SignedContractProposal)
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
		if !ok || sc.IsNil() || !sc.Subject.IsEqual(id) || !userapi.IsMembership(sc.Contract) {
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
