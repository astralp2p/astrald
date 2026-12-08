package user_test

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	nodesClient "github.com/astralp2p/astral-go/api/nodes/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// connectConfig is the config of the nodes of these tests: module defaults for user and apphost.
var connectConfig = nodetest.Config{"user": "", "apphost": ""}

// resolveOn asks target's nodes.resolve_endpoints, an op that checks ConnectAction, as from
// itself, through from's links.
func resolveOn(from, target *nodetest.Node) error {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	client := nodesClient.New(target.Identity(), core.NewClientAs(from.Node, from.Identity()))
	_, err := client.ResolveEndpoints(ctx, target.Identity())
	return err
}

func authOf(n *nodetest.Node) authmod.Module {
	return n.Modules().Find("auth").(authmod.Module)
}

// TestMemberReachesSiblingConnectivityOpButOutsiderDoesNot: on b, its sibling a reaches
// nodes.resolve_endpoints as itself. An outsider is refused, and stays refused once it holds a
// mod.nodes.connect_action contract that a signed and b indexed, because the member rule answers
// only for the member acting as itself.
func TestMemberReachesSiblingConnectivityOpButOutsiderDoesNot(t *testing.T) {
	outsider := nodetest.Run(t, connectConfig)
	a, b := nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	b.Bootstrap(string(a.Bootstrap("").Mnemonic))
	a.AddEndpoint(b)
	outsider.AddEndpoint(b)

	ctx := astral.NewContext(nil)
	// why: b learns of a sibling claimed apart from it through nearby or an introduction, and
	// either ends with b indexing the sibling's membership.
	info, err := a.User(a.Identity()).Info(ctx)
	if err != nil {
		t.Fatalf("user.info on a: %v", err)
	}
	if err := authOf(b).IndexContract(ctx, info.Contract); err != nil {
		t.Fatalf("b indexes a's membership: %v", err)
	}
	if !b.InSwarm(a.Identity()) {
		t.Fatal("a is not in b's swarm")
	}

	if err := resolveOn(a, b); err != nil {
		t.Fatalf("the member a on b: %v; want endpoints", err)
	}
	if err := resolveOn(outsider, b); !errors.Is(err, auth.ErrNotPermitted) {
		t.Fatalf("the outsider on b: %v; want %v", err, auth.ErrNotPermitted)
	}

	sc := &auth.SignedContract{Contract: &auth.Contract{
		Issuer:    a.Identity(),
		Subject:   outsider.Identity(),
		Permits:   []*auth.Permit{{Action: astral.String8(nodes.ConnectAction{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}}
	if _, err := authOf(a).SignIssuer(ctx, sc); err != nil {
		t.Fatalf("a signs as the issuer: %v", err)
	}
	if _, err := authOf(outsider).SignSubject(ctx, sc); err != nil {
		t.Fatalf("the outsider signs as the subject: %v", err)
	}
	if err := authOf(b).IndexContract(ctx, sc); err != nil {
		t.Fatalf("b indexes the contract a signed: %v", err)
	}

	if err := resolveOn(outsider, b); !errors.Is(err, auth.ErrNotPermitted) {
		t.Fatalf("the outsider holding a's connect_action contract on b: %v; want %v", err, auth.ErrNotPermitted)
	}
}
