package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// adminNetworkContracts is an auth module holding a fixed set of signed
// contracts. LocalSwarm reads swarm membership from it; every other method
// panics on the embedded nil interface.
type adminNetworkContracts struct {
	authmod.Module
	contracts []*auth.SignedContract
}

func (a *adminNetworkContracts) SignedContracts() authmod.ContractQueryBuilder {
	return &adminNetworkContractQuery{all: a.contracts}
}

// adminNetworkContractQuery filters by issuer alone.
//
// note: every staged contract is a membership, so WithAction narrows nothing
// here.
type adminNetworkContractQuery struct {
	all    []*auth.SignedContract
	issuer *astral.Identity
}

func (q *adminNetworkContractQuery) WithIssuer(id *astral.Identity) authmod.ContractQueryBuilder {
	q.issuer = id
	return q
}

func (q *adminNetworkContractQuery) WithSubject(*astral.Identity) authmod.ContractQueryBuilder {
	panic("LocalSwarm does not filter by subject")
}

func (q *adminNetworkContractQuery) WithAction(...astral.Object) authmod.ContractQueryBuilder {
	return q
}

func (q *adminNetworkContractQuery) Find(*astral.Context) (found []*auth.SignedContract, _ error) {
	for _, c := range q.all {
		if c.Issuer.IsEqual(q.issuer) {
			found = append(found, c)
		}
	}
	return found, nil
}

// adminNetworkMembership is a Member membership from issuer to subject.
func adminNetworkMembership(issuer, subject *astral.Identity) *auth.SignedContract {
	return tieredMembership(issuer, subject, user.TierMember)
}

// tieredMembership is a membership at tier from issuer to subject.
func tieredMembership(issuer, subject *astral.Identity, tier user.Tier) *auth.SignedContract {
	return &auth.SignedContract{Contract: user.NewMembership(issuer, subject, tier, time.Hour)}
}

func adminNetworkAction(actor *astral.Identity) *auth.AdminNetworkAction {
	return &auth.AdminNetworkAction{Action: auth.NewAction(actor)}
}

// TestAdminNetworkGrantsThisNodeBeforeAUserExists is the property the NAT link
// strategy depends on: an unclaimed node has an empty swarm, and it still
// queries its own nat and kcp ops as itself.
func TestAdminNetworkGrantsThisNodeBeforeAUserExists(t *testing.T) {
	nodeID := astral.GenerateIdentity()
	mod := &Module{node: &identityNode{id: nodeID}}

	if swarm := mod.LocalSwarm(); len(swarm) != 0 {
		t.Fatalf("an unclaimed node lists a swarm of %d; want none", len(swarm))
	}

	if !mod.AuthorizeAdminNetwork(nil, adminNetworkAction(nodeID)) {
		t.Fatal("this node must administer its own network before a user exists")
	}

	if mod.AuthorizeAdminNetwork(nil, adminNetworkAction(astral.GenerateIdentity())) {
		t.Fatal("a stranger must not administer an unclaimed node's network")
	}
}

// TestAdminNetworkGrantsThisNodeAndTrustedTiers pins the direct grant on a
// claimed node: the user, this node, and the user's unexpelled Trusted and
// Privileged members, and nobody else. A Member is refused.
//
// note: the authorizer reads no link table. A linked peer is refused unless it
// holds a membership, which "a node in another user's swarm" stands for here.
func TestAdminNetworkGrantsThisNodeAndTrustedTiers(t *testing.T) {
	mod, f := swarmFixture(t)

	for _, c := range f.cases() {
		// why: Trusted and Privileged keep the member-wide rule; a Member
		// keeps connectivity only.
		if c.actor == f.trusted || c.actor == f.privileged {
			c.want = true
		}
		if got := mod.AuthorizeAdminNetwork(nil, adminNetworkAction(c.actor)); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}
