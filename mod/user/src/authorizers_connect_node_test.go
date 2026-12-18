package user_test

import (
	"errors"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	nodesClient "github.com/astralp2p/astral-go/api/nodes/client"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// connectConfig is the config of the nodes of these tests: module defaults for user and apphost.
var connectConfig = nodetest.Config{"user": "", "apphost": ""}

// resolveOn asks target's nodes.resolve_endpoints, an op that asks ResolveEndpointsAction, as from
// itself, through from's links.
func resolveOn(from, target *nodetest.Node) error {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	client := nodesClient.New(target.Identity(), core.NewClientAs(from.Node, from.Identity()))
	_, err := client.ResolveEndpoints(ctx, target.Identity())
	return err
}

// linksOn asks target's nodes.links, an op that asks SeeLinksAction, as from itself, through
// from's links.
func linksOn(from, target *nodetest.Node) error {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	client := nodesClient.New(target.Identity(), core.NewClientAs(from.Node, from.Identity()))
	_, err := client.Links(ctx)
	return err
}

func authOf(n *nodetest.Node) authmod.Module {
	return n.Modules().Find("auth").(authmod.Module)
}

// indexSigned has issuer sign c as its issuer and subject as its subject, and target index it.
func indexSigned(t *testing.T, c *authapi.Contract, issuer, subject, target *nodetest.Node) {
	t.Helper()

	sc := signedBy(t, c, issuer, subject)
	if err := authOf(target).IndexContract(astral.NewContext(nil), sc); err != nil {
		t.Fatalf("%v indexes the contract: %v", target.Identity(), err)
	}
}

// storeSigned has issuer sign c as its issuer and subject as its subject, and
// adds it to the swarm state of target, which indexes it.
func storeSigned(t *testing.T, c *authapi.Contract, issuer, subject, target *nodetest.Node) {
	t.Helper()

	sc := signedBy(t, c, issuer, subject)
	if _, err := swarmStoreOf(t, target).Add(astral.NewContext(nil), sc); err != nil {
		t.Fatalf("%v adds the contract to its swarm state: %v", target.Identity(), err)
	}
}

// signedBy has issuer sign c as its issuer and subject as its subject.
func signedBy(t *testing.T, c *authapi.Contract, issuer, subject *nodetest.Node) *authapi.SignedContract {
	t.Helper()

	ctx := astral.NewContext(nil)
	sc := &authapi.SignedContract{Contract: c}
	if _, err := authOf(issuer).SignIssuer(ctx, sc); err != nil {
		t.Fatalf("%v signs as the issuer: %v", issuer.Identity(), err)
	}
	if _, err := authOf(subject).SignSubject(ctx, sc); err != nil {
		t.Fatalf("%v signs as the subject: %v", subject.Identity(), err)
	}
	return sc
}

// clauseTo is a contract from issuer to subject with one clause for action.
func clauseTo(issuer, subject *astral.Identity, action string) *authapi.Contract {
	return &authapi.Contract{
		Issuer:    issuer,
		Subject:   subject,
		Clauses:   []*authapi.Clause{{Type: astral.String8(action)}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}
}

// TestMemberKeepsConnectivityBetweenRealNodes: on a, a sibling m that the user made a Member
// reaches nodes.resolve_endpoints as itself, and is refused nodes.links. An outsider is refused
// resolve_endpoints, and stays refused when m signs it a contract for the action the op asks or
// for the member role delegable, because a's index refuses both clauses.
func TestMemberKeepsConnectivityBetweenRealNodes(t *testing.T) {
	a := nodetest.Run(t, connectConfig)
	m, outsider := nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	userID := a.Bootstrap("").Identity
	m.AddEndpoint(a)
	outsider.AddEndpoint(a)

	// why a membership signed here: a sibling claimed from the same words holds the claim's
	// Privileged membership. a holds the user's key after its claim and signs as the user.
	// why the swarm state: a indexes a contract m issued only once m's membership is in a's set.
	membership, err := user.NewMembership(userID, m.Identity(), nil, astral.Time(time.Now().Add(time.Hour)))
	if err != nil {
		t.Fatalf("new membership: %v", err)
	}
	storeSigned(t, membership, a, m, a)
	if !a.InSwarm(m.Identity()) {
		t.Fatal("m is not in a's swarm")
	}

	if err := resolveOn(m, a); err != nil {
		t.Fatalf("the Member m on a: %v; want endpoints", err)
	}
	if err := linksOn(m, a); !errors.Is(err, authapi.ErrNotPermitted) {
		t.Fatalf("nodes.links for the Member m on a: %v; want %v", err, authapi.ErrNotPermitted)
	}
	if err := resolveOn(outsider, a); !errors.Is(err, authapi.ErrNotPermitted) {
		t.Fatalf("the outsider on a: %v; want %v", err, authapi.ErrNotPermitted)
	}

	resolve := clauseTo(m.Identity(), outsider.Identity(), nodes.ResolveEndpointsAction{}.ObjectType())
	if err := authOf(a).IndexContract(astral.NewContext(nil), signedBy(t, resolve, m, outsider)); err != nil {
		t.Fatalf("a indexes m's resolve_endpoints contract: %v", err)
	}
	if err := resolveOn(outsider, a); !errors.Is(err, authapi.ErrNotPermitted) {
		t.Fatalf("the outsider after m's resolve_endpoints contract on a: %v; want %v", err, authapi.ErrNotPermitted)
	}

	member := clauseTo(m.Identity(), outsider.Identity(), user.SwarmMemberRole{}.ObjectType())
	member.Clauses[0].Delegation = 1
	if err := authOf(a).IndexContract(astral.NewContext(nil), signedBy(t, member, m, outsider)); !errors.Is(err, authapi.ErrInvalidClause) {
		t.Fatalf("a indexes m's delegable member role contract: %v; want %v", err, authapi.ErrInvalidClause)
	}
	if err := resolveOn(outsider, a); !errors.Is(err, authapi.ErrNotPermitted) {
		t.Fatalf("the outsider after m's member role contract on a: %v; want %v", err, authapi.ErrNotPermitted)
	}
}
