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

// why: user.carry_join needs only a link, and every entry a carrier files stays in every member's set.
const (
	maxOpenJoinRequestsPerCaller  = 4
	maxOpenJoinRequestsPerCarrier = 64
)

// openJoinRequest returns the open join request this node carries for joiner
// for powers, else files a new one unless a cap refuses it.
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

// proposeJoin returns the proposal that answers r, the one SwarmState holds
// or a new one this node files. This node issues it when it holds the manager
// role and r asks for no more than the trusted-member role, else the user.
// why the lookup: an ASN.1 signature is randomized, so a second signature would be a second entry.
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
	if (len(words) == 0 || slices.Equal(words, []string{userapi.SwarmTrustedMemberRole{}.PermitWord()})) &&
		mod.Auth.Authorize(ctx, &userapi.SwarmManagerRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(node)}}) {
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

// joinProposal returns the one proposal that answers r, whose entry ID is id.
// why no clock: the joiner, the issuer and the approver build the same body on different nodes.
func joinProposal(issuer *astral.Identity, id *astral.ObjectID, r *userapi.JoinRequest) (*userapi.ContractProposal, error) {
	words, err := userapi.ParsePowers(string(r.Powers))
	if err != nil {
		return nil, err
	}
	roles := make([]string, len(words))
	for i, w := range words {
		roles[i], _ = userapi.PowerRole(w)
	}
	expiry := userapi.JoinMembershipExpiry(r, usermod.DefaultContractValidity, astral.Time{})
	c, err := userapi.NewMembership(issuer, r.Joiner, id, expiry, roles...)
	if err != nil {
		return nil, err
	}
	return &userapi.ContractProposal{Contract: c, ProposedBy: r.Carrier}, nil
}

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

// membershipIn returns the membership of id in force at now that expires last, or nil; it reads no ban.
func membershipIn(set swarmstate.View, swarmUser, id *astral.Identity, now time.Time) (found *auth.SignedContract) {
	for _, sc := range swarmstate.Memberships(set, swarmUser, now) {
		if sc.Subject.IsEqual(id) && (found == nil || sc.ExpiresAt.Time().After(found.ExpiresAt.Time())) {
			found = sc
		}
	}
	return found
}
