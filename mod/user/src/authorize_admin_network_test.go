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

// why: it panics, since its callers build contract lists with no testing.TB
// at hand; an error is a broken fixture.
func adminNetworkMembership(issuer, subject *astral.Identity) *auth.SignedContract {
	c, err := user.NewMembership(issuer, subject, user.TierMember, nil, time.Hour)
	if err != nil {
		panic(err)
	}
	return &auth.SignedContract{Contract: c}
}

// membershipOf is user.NewMembership answering no request. An error fails t
// as a broken fixture.
func membershipOf(t testing.TB, issuer, subject *astral.Identity, tier user.Tier, validity time.Duration) *auth.Contract {
	t.Helper()
	c, err := user.NewMembership(issuer, subject, tier, nil, validity)
	if err != nil {
		t.Fatalf("new membership: %v", err)
	}
	return c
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

// TestAdminNetworkGrantsThisNodeAndPrivilegedNodes pins the direct grant on a
// claimed node: the user, this node and the user's unexpelled Privileged nodes,
// and nobody else.
//
// note: the authorizer reads no link table. A linked peer is refused unless the
// user made it Privileged, which "a node in another user's swarm" stands for
// here.
func TestAdminNetworkGrantsThisNodeAndPrivilegedNodes(t *testing.T) {
	nodeID, userID := astral.GenerateIdentity(), astral.GenerateIdentity()
	privileged, trusted, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	expelled, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	signed := func(issuer, subject *astral.Identity, tier user.Tier) *auth.SignedContract {
		return &auth.SignedContract{Contract: membershipOf(t, issuer, subject, tier, time.Hour)}
	}

	mod := banModule(t, userID)
	mod.node = &identityNode{id: nodeID}
	mod.Deps.Auth = &adminNetworkContracts{contracts: []*auth.SignedContract{
		signed(userID, nodeID, user.TierPrivilegedMember),
		signed(userID, privileged, user.TierPrivilegedMember),
		signed(userID, trusted, user.TierTrusted),
		signed(userID, member, user.TierMember),
		signed(userID, expelled, user.TierPrivilegedMember),
		signed(astral.GenerateIdentity(), outsider, user.TierPrivilegedMember),
	}}
	if err := mod.db.StoreExpulsion(sampleSigned(userID, expelled)); err != nil {
		t.Fatalf("store expulsion: %v", err)
	}

	cases := []struct {
		name  string
		actor *astral.Identity
		want  bool
	}{
		{"this node", nodeID, true},
		{"a Privileged node", privileged, true},
		{"a Trusted node", trusted, false},
		{"a Member", member, false},
		{"an expelled Privileged node", expelled, false},
		{"a node in another user's swarm", outsider, false},
		{"a stranger", astral.GenerateIdentity(), false},
		// note: the user administers the network directly, as it does for the
		// other node-wide actions.
		{"the user identity", userID, true},
		// note: a zero actor must not match the nil identity an unclaimed node answers.
		{"a zero actor", &astral.Identity{}, false},
		{"a nil actor", nil, false},
	}

	for _, c := range cases {
		if got := mod.AuthorizeAdminNetwork(nil, adminNetworkAction(c.actor)); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}

// TestMatrixTable pins the network rows of the authorizers matrix through the
// real auth walk: each cell is one caller acting as itself. A Member keeps
// ConnectAction only, and AdminNetwork admits the user and Privileged nodes.
//
// note: the outsider holds a Privileged membership from another user, so its
// row shows that only this swarm's tiers count.
func TestMatrixTable(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := connectWalk(t, userID, nodeID)
	callers := []struct {
		name string
		id   *astral.Identity
	}{
		{"Privileged", astral.GenerateIdentity()},
		{"Trusted", astral.GenerateIdentity()},
		{"Member", astral.GenerateIdentity()},
		{"outsider", astral.GenerateIdentity()},
		{"user", userID},
	}
	indexMembership(t, authority, userID, callers[0].id, user.TierPrivilegedMember, time.Hour)
	indexMembership(t, authority, userID, callers[1].id, user.TierTrusted, time.Hour)
	indexMembership(t, authority, userID, callers[2].id, user.TierMember, time.Hour)
	indexMembership(t, authority, astral.GenerateIdentity(), callers[3].id, user.TierPrivilegedMember, time.Hour)

	rows := []struct {
		action func(*astral.Identity) auth.ActionObject
		cells  []bool // in the order of callers
	}{
		{func(id *astral.Identity) auth.ActionObject { return adminNetworkAction(id) }, []bool{true, false, false, false, true}},
		{func(id *astral.Identity) auth.ActionObject { return connectAction(id) }, []bool{true, true, true, false, true}},
	}

	for _, row := range rows {
		for i, caller := range callers {
			action := row.action(caller.id)
			if got := authority.Authorize(astral.NewContext(nil), action); got != row.cells[i] {
				t.Errorf("%v for %s: authorized %v; want %v", action.ObjectType(), caller.name, got, row.cells[i])
			}
		}
	}
}

// TestAdminNetworkDelegatedByTier: a mod.auth.admin_network_action contract
// that a node of this swarm signs gives its subject AdminNetwork, and with it
// ConnectAction, only when the signer is Privileged. A Trusted node or a Member
// hands neither on.
func TestAdminNetworkDelegatedByTier(t *testing.T) {
	for _, c := range []struct {
		tier user.Tier
		want bool
	}{
		{user.TierPrivilegedMember, true},
		{user.TierTrusted, false},
		{user.TierMember, false},
	} {
		t.Run(string(c.tier), func(t *testing.T) {
			userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
			authority, _ := connectWalk(t, userID, nodeID)
			signer, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
			ctx := astral.NewContext(nil)

			indexMembership(t, authority, userID, signer, c.tier, time.Hour)
			indexPermit(t, authority, signer, subject, adminNetworkType, 0)

			if got := authority.Authorize(ctx, adminNetworkAction(subject)); got != c.want {
				t.Errorf("AdminNetwork for the subject: authorized %v; want %v", got, c.want)
			}
			if got := authority.Authorize(ctx, connectAction(subject)); got != c.want {
				t.Errorf("ConnectAction for the subject: authorized %v; want %v", got, c.want)
			}
		})
	}
}
