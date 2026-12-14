package user_test

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	dirClient "github.com/astralp2p/astral-go/api/dir/client"
	"github.com/astralp2p/astral-go/api/nodes"
	objectsClient "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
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

// repositoriesOn asks target's objects.repositories, an op that checks SeeObjects, as from
// itself, through from's links.
func repositoriesOn(from, target *nodetest.Node) error {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	_, err := objectsClient.New(target.Identity(), core.NewClientAs(from.Node, from.Identity())).Repositories(ctx)
	return err
}

// vfsOn asks target's op, a vfs op that takes a path and answers an entry or an ack, on
// target's own VFS at path, as from itself, through from's links. It returns the error the op
// sends, or nil.
func vfsOn(from, target *nodetest.Node, op, path string) error {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	client := core.NewClientAs(from.Node, from.Identity()).WithTarget(target.Identity())
	ch, err := client.QueryChannel(ctx, op, query.Args{"vfs": target.Identity(), "path": path})
	if err != nil {
		return err
	}
	defer ch.Close()
	return ch.Switch(
		func(*vfsapi.Entry) error { return channel.ErrBreak },
		channel.ExpectAck,
		channel.PassErrors,
		channel.FailOnEOF(),
		channel.WithContext(ctx),
	)
}

// probeService is the service discoverOn asks about.
const probeService = "probe"

// discoverOn asks target's auth module what services.discover asks for from's discovery of
// probeService on target. It returns auth.ErrNotPermitted on a refusal, as the probes that call
// an op do.
//
// note: nodetest runs no services module, so no node answers services.discover.
func discoverOn(from, target *nodetest.Node) error {
	action := &services.ServiceDiscoveryAction{
		Action:  auth.NewAction(from.Identity()),
		Service: probeService,
		NodeID:  target.Identity(),
	}
	if !authOf(target).Authorize(astral.NewContext(nil), action) {
		return auth.ErrNotPermitted
	}
	return nil
}

// infoOn asks target's user.info, an op that checks SeeSwarm on a claimed node, as from itself,
// through from's links.
func infoOn(from, target *nodetest.Node) error {
	ctx, cancel := netContext()
	defer cancel()
	_, err := userOn(from, target, from.Identity()).Info(ctx)
	return err
}

// manageSwarmProbes holds one op per action of ManageSwarmAction that
// TestManageSwarmLinkRootsAChainBetweenRealNodes pins. A Member that calls them as itself is
// refused each but user.info, the one op it passes, since every member reads the swarm as itself.
//
// note: objects.repositories checks SeeObjects, which is ManageUserDataAction's
// (TestManageUserDataNodeReadsObjects).
var manageSwarmProbes = map[string]func(from, target *nodetest.Node) error{
	"nodes.links":        linksOn,
	"dir.alias_map":      aliasMapOn,
	"objects.blueprints": blueprintsOn,
	"vfs.stat": func(from, target *nodetest.Node) error {
		return vfsOn(from, target, vfsapi.MethodStat, "/")
	},
	"vfs.mkdir": func(from, target *nodetest.Node) error {
		return vfsOn(from, target, vfsapi.MethodMkdir, "/probe")
	},
	"services.discover": discoverOn,
	"user.info":         infoOn,
}

// managementLink is a contract from issuer to subject that permits AdminNetwork,
// SeeNodeState, UseBlueprints and SeeObjects, VFS read and write of the VFS of vfsID, the
// discovery of probeService, and SeeSwarm, each delegable delegation hops further.
//
// why it panics: its callers pass it to indexSigned with no error at hand; an error is a
// broken fixture.
func managementLink(issuer, subject, vfsID *astral.Identity, delegation uint8) *auth.Contract {
	vfses, scope := astral.NewBundle(), astral.NewBundle()
	if err := vfses.Append(vfsID); err != nil {
		panic(err)
	}
	rule := &services.DiscoveryRule{Services: []astral.String8{probeService}}
	if err := scope.Append(&services.DiscoveryScope{Rules: []*services.DiscoveryRule{rule}}); err != nil {
		panic(err)
	}
	c := &auth.Contract{Issuer: issuer, Subject: subject, ExpiresAt: astral.Time(time.Now().Add(time.Hour))}
	for action, constraints := range map[string]*astral.Bundle{
		auth.AdminNetworkAction{}.ObjectType():         nil,
		auth.SeeNodeStateAction{}.ObjectType():         nil,
		auth.UseBlueprintsAction{}.ObjectType():        nil,
		auth.SeeObjectsAction{}.ObjectType():           nil,
		vfsapi.ReadAction{}.ObjectType():               vfses,
		vfsapi.WriteAction{}.ObjectType():              vfses,
		services.ServiceDiscoveryAction{}.ObjectType(): scope,
		user.SeeSwarmAction{}.ObjectType():             nil,
	} {
		c.Permits = append(c.Permits, &auth.Permit{
			Action:      astral.String8(action),
			Constraints: constraints,
			Delegation:  astral.Uint8(delegation),
		})
	}
	return c
}

// TestManageSwarmLinkRootsAChainBetweenRealNodes: on a, a sibling p that the user gave
// ManageSwarmAction calls every op of manageSwarmProbes as itself, and a sibling m that the
// user made a Member is refused each but user.info, since every member reads the swarm as
// itself. A node app that holds a contract from m for the actions of those ops is refused them
// on a, a third node to that link. Once p signs m a delegable contract for the same actions,
// app calls every op through the chain p→m→app, so the right comes from the holder's link.
//
// note: the VFS ops act on a's own VFS, which mod/user creates at start.
func TestManageSwarmLinkRootsAChainBetweenRealNodes(t *testing.T) {
	a := nodetest.Run(t, connectConfig)
	p, m, app := nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	userID := a.Bootstrap("").Identity
	// why the swarm state: a indexes a contract p or m issued only once that
	// sibling's membership is in a's set.
	for _, sibling := range []*nodetest.Node{p, m} {
		sibling.AddEndpoint(a)
		membership, err := user.NewMembership(userID, sibling.Identity(), nil, time.Hour)
		if err != nil {
			t.Fatalf("new membership: %v", err)
		}
		storeSigned(t, membership, a, sibling, a)
	}
	storeSigned(t, powerTo(t, userID, p.Identity(), manageSwarmAction), a, p, a)
	app.AddEndpoint(a)

	for op, probe := range manageSwarmProbes {
		if err := probe(p, a); err != nil {
			t.Errorf("%v for the ManageSwarmAction holder p on a: %v; want an answer", op, err)
		}
		err := probe(m, a)
		if op == "user.info" {
			// why: every member reads the swarm as itself (AuthorizeMemberSeeSwarm).
			if err != nil {
				t.Errorf("%v for the Member m on a: %v; want an answer", op, err)
			}
		} else if !errors.Is(err, auth.ErrNotPermitted) {
			t.Errorf("%v for the Member m on a: %v; want %v", op, err, auth.ErrNotPermitted)
		}
	}

	indexSigned(t, managementLink(m.Identity(), app.Identity(), a.Identity(), 0), m, app, a)
	for op, probe := range manageSwarmProbes {
		if err := probe(app, a); !errors.Is(err, auth.ErrNotPermitted) {
			t.Errorf("%v for app with m's contract alone on a: %v; want %v", op, err, auth.ErrNotPermitted)
		}
	}

	indexSigned(t, managementLink(p.Identity(), m.Identity(), a.Identity(), 1), p, m, a)
	for op, probe := range manageSwarmProbes {
		if err := probe(app, a); err != nil {
			t.Errorf("%v for app through p→m→app on a: %v; want an answer", op, err)
		}
	}
}

// phase3Actions holds the nine actions that a management contract holder hands on along a
// contract chain once phase 3 of the authorizers ticket is in, each asked of actor on node as
// the ops on node ask it, keyed by the management permit whose holder hands it on.
//
// note: ConnectAction has no permit of its own in managementLink. A caller holds it wherever it
// holds AdminNetwork (AuthorizeConnectAsNetworkAdmin).
func phase3Actions(actor, node *astral.Identity) map[auth.ActionObject]string {
	return map[auth.ActionObject]string{
		&auth.AdminNetworkAction{Action: auth.NewAction(actor)}:                                              manageSwarmAction,
		&nodes.ConnectAction{Action: auth.NewAction(actor)}:                                                  manageSwarmAction,
		&auth.SeeNodeStateAction{Action: auth.NewAction(actor)}:                                              manageSwarmAction,
		&auth.UseBlueprintsAction{Action: auth.NewAction(actor)}:                                             manageSwarmAction,
		&auth.SeeObjectsAction{Action: auth.NewAction(actor)}:                                                manageUserDataAction,
		&vfsapi.ReadAction{Action: auth.NewAction(actor), VFSID: node}:                                       manageSwarmAction,
		&vfsapi.WriteAction{Action: auth.NewAction(actor), VFSID: node}:                                      manageSwarmAction,
		&services.ServiceDiscoveryAction{Action: auth.NewAction(actor), Service: probeService, NodeID: node}: manageSwarmAction,
		&user.SeeSwarmAction{Action: auth.NewAction(actor)}:                                                  manageSwarmAction,
	}
}

// TestPhase3ActionsHaveManageSwarmHandlers is the completeness check of phase 3 of the
// authorizers ticket: for each of its nine actions, a booted node registers a handler that
// admits a management contract holder at a chain link. On a, the subject s of a contract from a
// sibling p is refused each action while p is a Member, holds each action of ManageSwarmAction
// once the user gives p ManageSwarmAction, and SeeObjects too once the user also gives p
// ManageUserDataAction.
//
// why a booted node: LoadDependencies registers the handlers, so an action whose holder
// handler is missing there, or registered NodeLocal, fails here.
func TestPhase3ActionsHaveManageSwarmHandlers(t *testing.T) {
	a, p, s := nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	userID := a.Bootstrap("").Identity
	ctx := astral.NewContext(nil)

	membership, err := user.NewMembership(userID, p.Identity(), nil, time.Hour)
	if err != nil {
		t.Fatalf("new membership: %v", err)
	}
	storeSigned(t, membership, a, p, a)
	// why after the membership: a indexes a contract p issued only once p's membership is in
	// a's swarm state.
	indexSigned(t, managementLink(p.Identity(), s.Identity(), a.Identity(), 0), p, s, a)
	held := map[string]bool{}
	for _, power := range []string{"", manageSwarmAction, manageUserDataAction} {
		if power != "" {
			storeSigned(t, powerTo(t, userID, p.Identity(), power), a, p, a)
			held[power] = true
		}
		for action, needs := range phase3Actions(s.Identity(), a.Identity()) {
			if got := authOf(a).Authorize(ctx, action); got != held[needs] {
				t.Errorf("%v for s through a contract of p on a, p holding %v: authorized %v; want %v", action.ObjectType(), held, got, held[needs])
			}
		}
	}
}

// TestManageUserDataNodeReadsObjects: on a, a sibling d that the user gave
// ManageUserDataAction calls objects.repositories, an op that checks SeeObjects, as itself, and
// is refused the VFS ops (c9_userdata). A sibling p that holds ManageSwarmAction alone and a
// Member m are refused objects.repositories. A node app that holds a contract from d for
// SeeObjects calls it through the chain d→app, since the holder clause answers at every hop.
func TestManageUserDataNodeReadsObjects(t *testing.T) {
	a := nodetest.Run(t, connectConfig)
	d, p, m := nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	app := nodetest.Run(t, connectConfig)
	userID := a.Bootstrap("").Identity
	for _, sibling := range []*nodetest.Node{d, p, m} {
		sibling.AddEndpoint(a)
		membership, err := user.NewMembership(userID, sibling.Identity(), nil, time.Hour)
		if err != nil {
			t.Fatalf("new membership: %v", err)
		}
		storeSigned(t, membership, a, sibling, a)
	}
	storeSigned(t, powerTo(t, userID, d.Identity(), manageUserDataAction), a, d, a)
	storeSigned(t, powerTo(t, userID, p.Identity(), manageSwarmAction), a, p, a)
	app.AddEndpoint(a)

	if err := repositoriesOn(d, a); err != nil {
		t.Errorf("objects.repositories for the ManageUserDataAction holder d on a: %v; want an answer", err)
	}
	for op, path := range map[string]string{vfsapi.MethodStat: "/", vfsapi.MethodMkdir: "/probe"} {
		if err := vfsOn(d, a, op, path); !errors.Is(err, auth.ErrNotPermitted) {
			t.Errorf("%v for the ManageUserDataAction holder d on a: %v; want %v", op, err, auth.ErrNotPermitted)
		}
	}
	for name, n := range map[string]*nodetest.Node{"the holder of ManageSwarmAction alone p": p, "the Member m": m} {
		if err := repositoriesOn(n, a); !errors.Is(err, auth.ErrNotPermitted) {
			t.Errorf("objects.repositories for %s on a: %v; want %v", name, err, auth.ErrNotPermitted)
		}
	}

	indexSigned(t, managementLink(d.Identity(), app.Identity(), a.Identity(), 0), d, app, a)
	if err := repositoriesOn(app, a); err != nil {
		t.Errorf("objects.repositories for app through d→app on a: %v; want an answer", err)
	}
}

// TestManageSwarmHoldsThePrivilegedRow: on a, a sibling p that the user gave ManageSwarmAction
// holds, as itself, every action of the former Privileged row (c9_privpowers), and SeeObjects
// only with ManageUserDataAction too (c9_userdata), each asked through a's auth module with the
// handlers LoadDependencies registers.
func TestManageSwarmHoldsThePrivilegedRow(t *testing.T) {
	a, p := nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	userID := a.Bootstrap("").Identity
	membership, err := user.NewMembership(userID, p.Identity(), nil, time.Hour)
	if err != nil {
		t.Fatalf("new membership: %v", err)
	}
	storeSigned(t, membership, a, p, a)
	storeSigned(t, powerTo(t, userID, p.Identity(), manageSwarmAction), a, p, a)

	ctx := astral.NewContext(nil)
	for action, needs := range phase3Actions(p.Identity(), a.Identity()) {
		if got, want := authOf(a).Authorize(ctx, action), needs == manageSwarmAction; got != want {
			t.Errorf("%v for p, a ManageSwarmAction holder, on a: authorized %v; want %v", action.ObjectType(), got, want)
		}
	}
}

// TestMembershipAloneHoldsNoPower: on a, a sibling m with a Membership and no management
// contract holds none of the actions of the management contracts as itself. It keeps
// ConnectAction and SeeSwarm, which membership grants a member acting as itself.
func TestMembershipAloneHoldsNoPower(t *testing.T) {
	a, m := nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	userID := a.Bootstrap("").Identity
	membership, err := user.NewMembership(userID, m.Identity(), nil, time.Hour)
	if err != nil {
		t.Fatalf("new membership: %v", err)
	}
	storeSigned(t, membership, a, m, a)

	ctx := astral.NewContext(nil)
	memberRights := map[string]bool{
		nodes.ConnectAction{}.ObjectType(): true,
		user.SeeSwarmAction{}.ObjectType(): true,
	}
	for action := range phase3Actions(m.Identity(), a.Identity()) {
		if got, want := authOf(a).Authorize(ctx, action), memberRights[action.ObjectType()]; got != want {
			t.Errorf("%v for m, a Member, on a: authorized %v; want %v", action.ObjectType(), got, want)
		}
	}
	for _, action := range []auth.ActionObject{
		&user.AdminSwarmAction{Action: auth.NewAction(m.Identity())},
		&user.ApproveJoinAction{Action: auth.NewAction(m.Identity())},
		&user.ApproveExpelAction{Action: auth.NewAction(m.Identity())},
	} {
		if authOf(a).Authorize(ctx, action) {
			t.Errorf("%v for m, a Member, on a: authorized; want refused", action.ObjectType())
		}
	}
}

// linkFor is a contract from issuer to subject with one undelegable permit for each of actions,
// without constraints.
func linkFor(issuer, subject *astral.Identity, actions ...string) *auth.Contract {
	c := &auth.Contract{Issuer: issuer, Subject: subject, ExpiresAt: astral.Time(time.Now().Add(time.Hour))}
	for _, action := range actions {
		c.Permits = append(c.Permits, &auth.Permit{Action: astral.String8(action)})
	}
	return c
}

// TestAuthorizerRegistrationsKept pins, on a booted node, how LoadDependencies registers the
// handlers that read the management contracts and membership: a holder clause answers at every
// hop of a chain (plain), a membership clause answers for the member as itself alone
// (NodeLocal), and this node's discovery clause answers for it as an issuer alone
// (ChainIssuer). The SeeObjects clause of ManageUserDataAction replaces the NodeLocal Trusted
// clause, so it is plain too (operator, 2026-12-14).
func TestAuthorizerRegistrationsKept(t *testing.T) {
	a := nodetest.Run(t, connectConfig)
	p, d, m := nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	s := nodetest.Run(t, connectConfig)
	userID := a.Bootstrap("").Identity
	for _, sibling := range []*nodetest.Node{p, d, m} {
		membership, err := user.NewMembership(userID, sibling.Identity(), nil, time.Hour)
		if err != nil {
			t.Fatalf("new membership: %v", err)
		}
		storeSigned(t, membership, a, sibling, a)
	}
	storeSigned(t, powerTo(t, userID, p.Identity(), manageSwarmAction), a, p, a)
	storeSigned(t, powerTo(t, userID, d.Identity(), manageUserDataAction), a, d, a)

	adminSwarm := user.AdminSwarmAction{}.ObjectType()
	approveJoin, approveExpel := user.ApproveJoinAction{}.ObjectType(), user.ApproveExpelAction{}.ObjectType()
	seeObjects, seeSwarm := auth.SeeObjectsAction{}.ObjectType(), user.SeeSwarmAction{}.ObjectType()
	connect := nodes.ConnectAction{}.ObjectType()
	indexSigned(t, linkFor(p.Identity(), s.Identity(), adminSwarm, approveJoin, approveExpel), p, s, a)
	indexSigned(t, linkFor(d.Identity(), s.Identity(), seeObjects), d, s, a)

	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		name   string
		action auth.ActionObject
		want   bool
	}{
		{"AdminSwarm (plain), from a ManageSwarmAction holder",
			&user.AdminSwarmAction{Action: auth.NewAction(s.Identity())}, true},
		{"ApproveJoin (plain), from a ManageSwarmAction holder",
			&user.ApproveJoinAction{Action: auth.NewAction(s.Identity())}, true},
		{"ApproveExpel (plain), from a ManageSwarmAction holder",
			&user.ApproveExpelAction{Action: auth.NewAction(s.Identity())}, true},
		{"SeeObjects (plain), from a ManageUserDataAction holder",
			&auth.SeeObjectsAction{Action: auth.NewAction(s.Identity())}, true},
	} {
		if got := authOf(a).Authorize(ctx, c.action); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}

	// why a node of its own: indexSigned has the subject sign, so it needs the subject's key.
	ms := nodetest.Run(t, connectConfig)
	indexSigned(t, linkFor(m.Identity(), ms.Identity(), seeSwarm, connect), m, ms, a)
	for _, c := range []struct {
		name  string
		actor *astral.Identity
		want  bool
	}{
		{"the Member m as itself", m.Identity(), true},
		{"the subject of m's contract (NodeLocal)", ms.Identity(), false},
	} {
		for _, action := range []auth.ActionObject{
			&user.SeeSwarmAction{Action: auth.NewAction(c.actor)},
			&nodes.ConnectAction{Action: auth.NewAction(c.actor)},
		} {
			if got := authOf(a).Authorize(ctx, action); got != c.want {
				t.Errorf("%v for %s: authorized %v; want %v", action.ObjectType(), c.name, got, c.want)
			}
		}
	}

	// why a's own link: this node's discovery clause answers for it as the issuer of a contract
	// alone (ChainIssuer), so its subject discovers and a local caller promoted to a does not.
	as := nodetest.Run(t, connectConfig)
	indexSigned(t, managementLink(a.Identity(), as.Identity(), a.Identity(), 0), a, as, a)
	for _, c := range []struct {
		name  string
		actor *astral.Identity
		want  bool
	}{
		{"the subject of a's contract (ChainIssuer)", as.Identity(), true},
		{"a itself", a.Identity(), false},
	} {
		action := &services.ServiceDiscoveryAction{Action: auth.NewAction(c.actor), Service: probeService, NodeID: a.Identity()}
		if got := authOf(a).Authorize(ctx, action); got != c.want {
			t.Errorf("ServiceDiscovery for %s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}
