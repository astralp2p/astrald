package user_test

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	dirClient "github.com/astralp2p/astral-go/api/dir/client"
	objectsClient "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
)

// aliasMapOn asks target's dir.alias_map, an op that checks SeeNodeState, as from itself,
// through from's links.
func aliasMapOn(from, target *nodetest.Node) error {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	_, err := dirClient.New(target.Identity(), core.NewClientAs(from.Node, from.Identity())).AliasMap(ctx)
	return err
}

// blueprintsOn asks target's objects.blueprints, an op that checks UseBlueprints, as from
// itself, through from's links.
func blueprintsOn(from, target *nodetest.Node) error {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	_, err := objectsClient.New(target.Identity(), core.NewClientAs(from.Node, from.Identity())).Blueprints(ctx)
	return err
}

// privilegedProbes holds one op per action of the Privileged row that
// TestPrivilegedLinkRootsAChainBetweenRealNodes pins.
var privilegedProbes = map[string]func(from, target *nodetest.Node) error{
	"nodes.links":        linksOn,
	"dir.alias_map":      aliasMapOn,
	"objects.blueprints": blueprintsOn,
}

// privilegedLink is a contract from issuer to subject that permits AdminNetwork,
// SeeNodeState and UseBlueprints, each delegable delegation hops further.
func privilegedLink(issuer, subject *astral.Identity, delegation uint8) *auth.Contract {
	c := &auth.Contract{Issuer: issuer, Subject: subject, ExpiresAt: astral.Time(time.Now().Add(time.Hour))}
	for _, action := range []string{
		auth.AdminNetworkAction{}.ObjectType(),
		auth.SeeNodeStateAction{}.ObjectType(),
		auth.UseBlueprintsAction{}.ObjectType(),
	} {
		c.Permits = append(c.Permits, &auth.Permit{Action: astral.String8(action), Delegation: astral.Uint8(delegation)})
	}
	return c
}

// TestPrivilegedLinkRootsAChainBetweenRealNodes: on a, a sibling p that the user made
// Privileged calls nodes.links, dir.alias_map and objects.blueprints as itself, and a sibling
// m that the user made a Member is refused all three. A node app that holds a contract from m
// for the three actions is refused them on a, a third node to that link. Once p signs m a
// delegable contract for the same actions, app calls all three through the chain p→m→app, so
// the right comes from the Privileged link.
func TestPrivilegedLinkRootsAChainBetweenRealNodes(t *testing.T) {
	a := nodetest.Run(t, connectConfig)
	p, m, app := nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	userID := a.Bootstrap("").Identity
	// why the swarm state: a indexes a contract p or m issued only once that
	// sibling's membership is in a's set.
	for sibling, tier := range map[*nodetest.Node]user.Tier{p: user.TierPrivilegedMember, m: user.TierMember} {
		sibling.AddEndpoint(a)
		membership, err := user.NewMembership(userID, sibling.Identity(), tier, nil, time.Hour)
		if err != nil {
			t.Fatalf("new %v membership: %v", tier, err)
		}
		storeSigned(t, membership, a, sibling, a)
	}
	app.AddEndpoint(a)

	for op, probe := range privilegedProbes {
		if err := probe(p, a); err != nil {
			t.Errorf("%v for the Privileged p on a: %v; want an answer", op, err)
		}
		if err := probe(m, a); !errors.Is(err, auth.ErrNotPermitted) {
			t.Errorf("%v for the Member m on a: %v; want %v", op, err, auth.ErrNotPermitted)
		}
	}

	indexSigned(t, privilegedLink(m.Identity(), app.Identity(), 0), m, app, a)
	for op, probe := range privilegedProbes {
		if err := probe(app, a); !errors.Is(err, auth.ErrNotPermitted) {
			t.Errorf("%v for app with m's contract alone on a: %v; want %v", op, err, auth.ErrNotPermitted)
		}
	}

	indexSigned(t, privilegedLink(p.Identity(), m.Identity(), 1), p, m, a)
	for op, probe := range privilegedProbes {
		if err := probe(app, a); err != nil {
			t.Errorf("%v for app through p→m→app on a: %v; want an answer", op, err)
		}
	}
}
