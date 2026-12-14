package user

import (
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// adminNetworkContracts is an auth module holding a fixed set of signed
// contracts. LocalSwarm and Holds read them; every other method panics on the
// embedded nil interface.
type adminNetworkContracts struct {
	authmod.Module
	contracts []*auth.SignedContract
}

func (a *adminNetworkContracts) SignedContracts() authmod.ContractQueryBuilder {
	return &adminNetworkContractQuery{all: a.contracts}
}

// adminNetworkContractQuery filters by issuer, subject and action, as the
// auth index does.
type adminNetworkContractQuery struct {
	all     []*auth.SignedContract
	issuer  *astral.Identity
	subject *astral.Identity
	actions []astral.Object
}

func (q *adminNetworkContractQuery) WithIssuer(id *astral.Identity) authmod.ContractQueryBuilder {
	q.issuer = id
	return q
}

func (q *adminNetworkContractQuery) WithSubject(id *astral.Identity) authmod.ContractQueryBuilder {
	q.subject = id
	return q
}

func (q *adminNetworkContractQuery) WithAction(actions ...astral.Object) authmod.ContractQueryBuilder {
	q.actions = append(q.actions, actions...)
	return q
}

func (q *adminNetworkContractQuery) Find(*astral.Context) (found []*auth.SignedContract, _ error) {
	for _, c := range q.all {
		if (q.issuer == nil || c.Issuer.IsEqual(q.issuer)) && (q.subject == nil || c.Subject.IsEqual(q.subject)) &&
			slices.ContainsFunc(q.actions, func(a astral.Object) bool { return len(c.HasPermit(a.ObjectType())) > 0 }) {
			found = append(found, c)
		}
	}
	return found, nil
}

// why: it panics, since its callers build contract lists with no testing.TB
// at hand; an error is a broken fixture.
func adminNetworkMembership(issuer, subject *astral.Identity) *auth.SignedContract {
	c, err := user.NewMembership(issuer, subject, nil, time.Hour)
	if err != nil {
		panic(err)
	}
	return &auth.SignedContract{Contract: c}
}

// membershipOf is user.NewMembership answering no request. An error fails t
// as a broken fixture.
func membershipOf(t testing.TB, issuer, subject *astral.Identity, validity time.Duration) *auth.Contract {
	t.Helper()
	c, err := user.NewMembership(issuer, subject, nil, validity)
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

// TestAdminNetworkGrantsThisNodeAndSwarmManagers pins the direct grant on a
// claimed node for the cells TestMatrixTable leaves out: this node, an expelled
// ManageSwarmAction holder, and the zero and nil actors.
//
// note: TestMatrixTable carries the power cells and the user through a walk
// that asks this handler for AdminNetwork.
// why the expelled and zero cells here: the walk refuses them before it asks
// any handler, so only a direct call reaches this handler with them.
// note: the ManageSwarmAction holder is the control for the expelled one.
// note: this node holds a Member membership, so its cell shows that the node
// clause does not read the management contracts.
func TestAdminNetworkGrantsThisNodeAndSwarmManagers(t *testing.T) {
	nodeID, userID := astral.GenerateIdentity(), astral.GenerateIdentity()
	swarmManager, expelled := astral.GenerateIdentity(), astral.GenerateIdentity()

	mod := banModule(t, userID)
	mod.node = &identityNode{id: nodeID}
	mod.Deps.Auth = &adminNetworkContracts{contracts: []*auth.SignedContract{
		adminNetworkMembership(userID, nodeID),
		{Contract: membershipContract(t, userID, swarmManager, time.Hour)},
		{Contract: powerContract(t, userID, swarmManager, manageSwarmAction, time.Hour)},
		{Contract: membershipContract(t, userID, expelled, time.Hour)},
		{Contract: powerContract(t, userID, expelled, manageSwarmAction, time.Hour)},
	}}
	seedBans(t, mod, sampleSigned(userID, expelled))

	cases := []struct {
		name  string
		actor *astral.Identity
		want  bool
	}{
		{"this node", nodeID, true},
		{"a ManageSwarmAction holder", swarmManager, true},
		{"an expelled ManageSwarmAction holder", expelled, false},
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
// ConnectAction only, and AdminNetwork admits the user and ManageSwarmAction holders.
//
// note: the user administers the network directly, as it does for the other
// node-wide actions.
// note: the outsider holds a Membership and ManageSwarmAction from another user, so its
// cells show that only this swarm's contracts count.
// note: the authorizers read no link table, so a linked peer holds only what
// its contracts in this swarm gives it.
func TestMatrixTable(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := connectWalk(t, userID, nodeID)
	swarmManager, dataManager := astral.GenerateIdentity(), astral.GenerateIdentity()
	member, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, dataManager, time.Hour, manageUserDataAction)
	seedMembership(t, authority, userID, member, time.Hour)
	seedMember(t, authority, astral.GenerateIdentity(), outsider, time.Hour, manageSwarmAction)

	cells := []struct {
		caller                string
		id                    *astral.Identity
		adminNetwork, connect bool
	}{
		{"ManageSwarmAction holder", swarmManager, true, true},
		{"ManageUserDataAction holder", dataManager, false, true},
		{"Member", member, false, true},
		{"outsider", outsider, false, false},
		{"user", userID, true, true},
	}

	ctx := astral.NewContext(nil)
	for _, c := range cells {
		if got := authority.Authorize(ctx, adminNetworkAction(c.id)); got != c.adminNetwork {
			t.Errorf("AdminNetwork for %s: authorized %v; want %v", c.caller, got, c.adminNetwork)
		}
		if got := authority.Authorize(ctx, connectAction(c.id)); got != c.connect {
			t.Errorf("ConnectAction for %s: authorized %v; want %v", c.caller, got, c.connect)
		}
	}
}

// TestSwarmManagerAdminNetworkClauseRootsChain: a ManageSwarmAction holder heads an
// AdminNetwork chain on this node. Its mod.auth.admin_network_action permit
// gives its subject AdminNetwork and, with it, ConnectAction. A host→app link
// from a Member host gives the app neither, and a delegable permit from the
// ManageSwarmAction holder to that host carries both on to the app, so the right comes
// from the holder's link.
func TestSwarmManagerAdminNetworkClauseRootsChain(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := connectWalk(t, userID, nodeID)
	swarmManager, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	host, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMembership(t, authority, userID, host, time.Hour)
	indexPermit(t, authority, swarmManager, subject, adminNetworkType, 0)
	indexPermit(t, authority, host, app, adminNetworkType, 0)
	ctx := astral.NewContext(nil)

	if !authority.Authorize(ctx, adminNetworkAction(subject)) || !authority.Authorize(ctx, connectAction(subject)) {
		t.Fatal("the subject of a ManageSwarmAction holder's permit must hold AdminNetwork and ConnectAction")
	}
	if authority.Authorize(ctx, adminNetworkAction(app)) || authority.Authorize(ctx, connectAction(app)) {
		t.Fatal("a host→app link from a Member must give the app nothing here")
	}

	indexPermit(t, authority, swarmManager, host, adminNetworkType, 1)

	if !authority.Authorize(ctx, adminNetworkAction(app)) || !authority.Authorize(ctx, connectAction(app)) {
		t.Fatal("the app must hold AdminNetwork and ConnectAction through the holder's link")
	}
}

// TestMemberDataManagerAdminNetworkNodeLocal: a ManageUserDataAction holder and a Member hold no
// AdminNetwork, and hold ConnectAction as themselves alone. A delegable
// mod.auth.admin_network_action permit either signs gives its subject neither
// action, and a delegable mod.nodes.connect_action permit gives its subject no
// ConnectAction.
func TestMemberDataManagerAdminNetworkNodeLocal(t *testing.T) {
	for _, c := range []struct {
		name   string
		powers []string
	}{
		{"ManageUserDataAction holder", []string{manageUserDataAction}},
		{"member", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
			authority, _ := connectWalk(t, userID, nodeID)
			signer, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
			connectSubject := astral.GenerateIdentity()
			seedMember(t, authority, userID, signer, time.Hour, c.powers...)
			indexPermit(t, authority, signer, subject, adminNetworkType, 1)
			indexPermit(t, authority, signer, connectSubject, connectType, 1)
			ctx := astral.NewContext(nil)

			if authority.Authorize(ctx, adminNetworkAction(signer)) {
				t.Error("the signer holds AdminNetwork as itself")
			}
			if !authority.Authorize(ctx, connectAction(signer)) {
				t.Error("the signer is refused ConnectAction as itself")
			}
			if authority.Authorize(ctx, adminNetworkAction(subject)) {
				t.Error("the subject holds AdminNetwork through the signer's permit")
			}
			if authority.Authorize(ctx, connectAction(subject)) {
				t.Error("the subject holds ConnectAction through the signer's permit")
			}
			if authority.Authorize(ctx, connectAction(connectSubject)) {
				t.Error("the subject of the signer's connect_action permit holds ConnectAction")
			}
		})
	}
}
