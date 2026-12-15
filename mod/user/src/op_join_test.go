package user

import (
	"errors"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/api/ip"
	"github.com/astralp2p/astral-go/api/nearby"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astral-go/sig"
	dirmod "github.com/astralp2p/astrald/mod/dir"
	nearbymod "github.com/astralp2p/astrald/mod/nearby"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// swarmNode is the unclaimed node user.join runs on. Every query it routes
// reaches the swarm node, which answers it with answer, while routes holds a
// route to the swarm node; without one the query fails with route not found.
// The node records each routed query, the zone it was routed in and when.
type swarmNode struct {
	astral.Node
	id     *astral.Identity
	answer astral.Object
	routes *joinNodes
	routed chan routedQuery
}

type routedQuery struct {
	query *astral.Query
	zone  astral.Zone
	at    time.Time
}

func (n *swarmNode) Identity() *astral.Identity { return n.id }

func (n *swarmNode) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	n.routed <- routedQuery{query: q.Query, zone: ctx.Zone(), at: time.Now()}
	if !n.routes.hasRoute(q.Target) {
		return query.RouteNotFound()
	}
	op, err := routing.NewOp(func(_ *astral.Context, q *routing.IncomingQuery) error {
		return q.Accept().Send(n.answer)
	})
	if err != nil {
		return nil, err
	}
	return op.RouteQuery(ctx, q, w)
}

// namedDir resolves the names it holds and refuses every other name.
type namedDir struct {
	dirmod.Module
	names map[string]*astral.Identity
}

func (d *namedDir) ResolveIdentity(name string) (*astral.Identity, error) {
	if id, ok := d.names[name]; ok {
		return id, nil
	}
	return nil, errors.New("unknown name")
}

// joinNodes is the nodes module of the joining node: the swarm node resolves
// one endpoint from routeAt on, and nothing while routeAt is nil. Only linked
// is linked; nil links no node.
type joinNodes struct {
	nodesmod.Module
	target  *astral.Identity
	linked  *astral.Identity
	routeAt atomic.Pointer[time.Time]
}

func (n *joinNodes) IsLinked(id *astral.Identity) bool {
	return n.linked != nil && id.IsEqual(n.linked)
}

func (n *joinNodes) ResolveEndpoints(_ *astral.Context, id *astral.Identity) (<-chan *nodes.EndpointWithTTL, error) {
	if !n.hasRoute(id) {
		return sig.ArrayToChan([]*nodes.EndpointWithTTL{}), nil
	}
	ep := &tcp.Endpoint{IP: ip.IP{192, 168, 1, 20}, Port: 1791}
	return sig.ArrayToChan([]*nodes.EndpointWithTTL{nodes.NewEndpointWithTTL(ep, time.Minute)}), nil
}

// hasRoute reports whether id is the swarm node and resolves an endpoint now.
func (n *joinNodes) hasRoute(id *astral.Identity) bool {
	at := n.routeAt.Load()
	return id.IsEqual(n.target) && at != nil && !time.Now().Before(*at)
}

// joinNearby is the nearby module of the joining node, in mode. A scan hands
// the swarm node's stealth status to the user module's recognizer, as nearby
// does, and, when the swarm node answers (replyAfter >= 0), makes it resolve
// replyAfter later.
type joinNearby struct {
	nearbymod.Module
	mod        *Module
	routes     *joinNodes
	status     *nearby.StatusMessage
	replyAfter time.Duration
	mode       nearby.Mode

	scans      atomic.Uint64
	recognized atomic.Pointer[nearbymod.Recognition]
}

func (n *joinNearby) Mode() nearby.Mode { return n.mode }

func (n *joinNearby) Scan() error {
	n.scans.Add(1)
	n.recognized.Store(n.mod.RecognizeStatus(n.status))
	if n.replyAfter >= 0 {
		at := time.Now().Add(n.replyAfter)
		n.routes.routeAt.Store(&at)
	}
	return nil
}

// errDeclined is a refusal the swarm node of a joinFixture may answer.
var errDeclined = astral.NewError("declined")

type joinFixture struct {
	mod       *Module
	node      *swarmNode
	routes    *joinNodes
	nearby    *joinNearby
	swarmID   *astral.Identity
	swarmUser *astral.Identity
}

// newJoinFixture is an unclaimed, ready node in the Visible mode that names
// its swarm node "swarm", the zero identity "anyone" and itself "self", and
// holds no ban. The swarm node resolves from the start; a scan answers with
// its stealth status at once.
func newJoinFixture(t *testing.T, answer astral.Object) *joinFixture {
	t.Helper()
	f := &joinFixture{swarmID: astral.GenerateIdentity(), swarmUser: astral.GenerateIdentity()}
	f.routes = &joinNodes{target: f.swarmID}
	start := time.Time{}
	f.routes.routeAt.Store(&start)
	f.node = &swarmNode{id: astral.GenerateIdentity(), answer: answer, routes: f.routes, routed: make(chan routedQuery, 1)}
	f.mod = &Module{
		Deps: Deps{Dir: &namedDir{names: map[string]*astral.Identity{
			"swarm":  f.swarmID,
			"anyone": astral.Anyone,
			"self":   f.node.id,
		}}, Apphost: &tokenIssuer{state: user.StateUnclaimed}, Sys: &tokenIssuer{state: user.StateUnclaimed},
			Nodes: f.routes},
		node:  f.node,
		log:   log.New(f.node.id),
		ready: make(chan struct{}),
	}
	close(f.mod.ready)
	f.mod.bans.Store(&banSet{})
	f.nearby = &joinNearby{mod: f.mod, routes: f.routes, status: statusOf(t, stealthHint(t, f.swarmID, f.swarmUser)), mode: nearby.ModeVisible}
	f.mod.Nearby = f.nearby
	return f
}

// unroute makes the swarm node resolve nothing until a scan answers
// replyAfter later; a negative replyAfter never answers.
func (f *joinFixture) unroute(replyAfter time.Duration) {
	f.routes.routeAt.Store(nil)
	f.nearby.replyAfter = replyAfter
}

// routeJoin sends one user.join query from caller with origin, in a context
// without the Network zone, as a session without a token has. The requester
// stays connected until the op returns. A rejected query answers the
// rejection.
func routeJoin(t *testing.T, f *joinFixture, caller *astral.Identity, origin, queryString string) ([]astral.Object, error) {
	t.Helper()

	op, err := routing.NewOp(f.mod.OpJoin)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	reports := make(chan *routing.Report, 1)
	op.LogFunc = func(r *routing.Report) { reports <- r }

	ctx, cancel := astral.NewContext(nil).ExcludeZone(astral.ZoneNetwork).WithTimeout(10 * time.Second)
	defer cancel()

	q := astral.Launch(query.New(caller, f.node.id, queryString, nil))
	if origin != "" {
		q.Extra.Set("origin", origin)
	}

	w := &answerWriter{}
	requester, err := op.RouteQuery(ctx, q, w)
	if err != nil {
		return nil, err
	}
	defer requester.Close()

	select {
	case <-reports:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never returned")
	}
	return w.objects(t), nil
}

// TestJoinAsksTheNodeToCarryIt: user.join sends user.carry_join, with no
// argument, to the named node, as this node and with the Network zone, and
// answers what ends the carry, here the swarm node's refusal.
func TestJoinAsksTheNodeToCarryIt(t *testing.T) {
	f := newJoinFixture(t, errDeclined)

	objs, err := routeJoin(t, f, f.node.id, astral.OriginLocal, "user.join?node=swarm")
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	routed := <-f.node.routed
	if !routed.query.Target.IsEqual(f.swarmID) {
		t.Fatalf("request sent to %v; want the swarm node %v", routed.query.Target, f.swarmID)
	}
	if !routed.query.Caller.IsEqual(f.node.id) {
		t.Fatalf("request sent as %v; want the node %v", routed.query.Caller, f.node.id)
	}
	op, params := query.Parse(routed.query.QueryString.String())
	if op != user.OpCarryJoin || len(params) != 0 {
		t.Fatalf("request %q; want %v with no argument", routed.query.QueryString, user.OpCarryJoin)
	}
	if !routed.zone.Is(astral.ZoneNetwork) {
		t.Fatalf("request routed in zone %v; want the Network zone", routed.zone)
	}
	requireErrorContaining(t, objs, errDeclined.Error())
}

// requireErrorContaining fails unless objs is one error_message that contains text.
func requireErrorContaining(t *testing.T, objs []astral.Object, text string) {
	t.Helper()
	if len(objs) != 1 || objs[0].ObjectType() != "error_message" {
		t.Fatalf("the op answered %v; want one error_message", objs)
	}
	if got := objs[0].(astral.Error).Error(); !strings.Contains(got, text) {
		t.Fatalf("error %q; want %q", got, text)
	}
}

// TestJoinAnswersTheSwarmNodesRefusal: a request the swarm node declines is
// answered with the swarm node's error.
func TestJoinAnswersTheSwarmNodesRefusal(t *testing.T) {
	f := newJoinFixture(t, errDeclined)

	objs, err := routeJoin(t, f, f.node.id, "", "user.join?node=swarm")
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	requireErrorContaining(t, objs, errDeclined.Error())
}

// TestJoinRejects: every refused query is answered with a single
// error_message, and no request leaves the node.
func TestJoinRejects(t *testing.T) {
	cases := []struct {
		name   string
		origin string
		caller func(f *joinFixture) *astral.Identity
		node   string
		answer astral.Error
	}{
		{"network origin", astral.OriginNetwork, func(f *joinFixture) *astral.Identity { return f.node.id }, "swarm", astral.NewErrOriginNotAllowed(astral.OriginNetwork)},
		{"mcp origin", astral.OriginMCP, func(f *joinFixture) *astral.Identity { return f.node.id }, "swarm", astral.NewErrOriginNotAllowed(astral.OriginMCP)},
		{"caller other than the node", "", func(*joinFixture) *astral.Identity { return astral.GenerateIdentity() }, "swarm", auth.ErrNotPermitted},
		{"unknown node", "", func(f *joinFixture) *astral.Identity { return f.node.id }, "nobody", dir.ErrUnknownIdentity},
		{"anonymous node", "", func(f *joinFixture) *astral.Identity { return f.node.id }, "anyone", astral.ErrZeroIdentity},
		{"this node", "", func(f *joinFixture) *astral.Identity { return f.node.id }, "self", user.ErrJoinSelf},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newJoinFixture(t, &auth.SignedContract{})

			objs, err := routeJoin(t, f, c.caller(f), c.origin, "user.join?node="+c.node)
			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if len(objs) != 1 || objs[0].ObjectType() != "error_message" || objs[0].(astral.Error).Error() != c.answer.Error() {
				t.Fatalf("the op answered %v; want %q", objs, c.answer)
			}
			select {
			case routed := <-f.node.routed:
				t.Fatalf("the node sent %v", routed.query.QueryString)
			default:
			}
		})
	}
}

// TestJoinRefusesAClaimedNode: a claimed node answers user.ErrAlreadyClaimed,
// and no request leaves the node.
func TestJoinRefusesAClaimedNode(t *testing.T) {
	f := newJoinFixture(t, &auth.SignedContract{})
	err := f.mod.config.ActiveContract.Set(nil, &auth.SignedContract{Contract: &auth.Contract{Issuer: astral.GenerateIdentity()}})
	if err != nil {
		t.Fatalf("seed active contract: %v", err)
	}

	objs, err := routeJoin(t, f, f.node.id, "", "user.join?node=swarm")
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if len(objs) != 1 || objs[0].ObjectType() != "error_message" {
		t.Fatalf("the op answered %v; want one error_message", objs)
	}
	if got, want := objs[0].(astral.Error).Error(), user.ErrAlreadyClaimed.Error(); got != want {
		t.Fatalf("error %q; want %q", got, want)
	}
	select {
	case routed := <-f.node.routed:
		t.Fatalf("the node sent %v", routed.query.QueryString)
	default:
	}
}

// TestJoinAdmitsTheManager: the appointed manager asks with its App identity,
// and the request still goes to the swarm node as this node.
func TestJoinAdmitsTheManager(t *testing.T) {
	f := newJoinFixture(t, errDeclined)
	manager := astral.GenerateIdentity()
	f.mod.Apphost = &tokenIssuer{state: user.StateUnclaimed, manager: manager}
	f.mod.Sys = f.mod.Apphost.(*tokenIssuer)

	objs, err := routeJoin(t, f, manager, astral.OriginLocal, "user.join?node=swarm")
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	routed := <-f.node.routed
	if !routed.query.Caller.IsEqual(f.node.id) {
		t.Fatalf("request sent as %v; want the node %v", routed.query.Caller, f.node.id)
	}
	requireErrorContaining(t, objs, errDeclined.Error())
}

// TestAdmitJoinAcceptsInvitationFromTheNamedCarrier: the swarm node invites
// this unclaimed node over a link, naming itself, and the request goes to the
// swarm node as this node.
func TestAdmitJoinAcceptsInvitationFromTheNamedCarrier(t *testing.T) {
	f := newJoinFixture(t, errDeclined)
	f.routes.linked = f.swarmID

	objs, err := routeJoin(t, f, f.swarmID, astral.OriginNetwork, "user.join?node=swarm")
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	requireErrorContaining(t, objs, errDeclined.Error())
	// note: the op has returned, so a request it sent is buffered.
	select {
	case routed := <-f.node.routed:
		if !routed.query.Target.IsEqual(f.swarmID) || !routed.query.Caller.IsEqual(f.node.id) {
			t.Fatalf("request sent to %v as %v; want the swarm node %v as the node %v",
				routed.query.Target, routed.query.Caller, f.swarmID, f.node.id)
		}
	default:
		t.Fatal("no request left the node")
	}
}

// requireInvitationRefused routes an invitation of this node from caller
// with origin and fails unless it is answered want and no request leaves the
// node.
func requireInvitationRefused(t *testing.T, f *joinFixture, caller *astral.Identity, origin string, want error) {
	t.Helper()

	objs, err := routeJoin(t, f, caller, origin, "user.join?node=swarm")
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	requireErrorContaining(t, objs, want.Error())
	select {
	case routed := <-f.node.routed:
		t.Fatalf("the node sent %v", routed.query.QueryString)
	default:
	}
}

// TestAdmitJoinRefusesInvitationFromAnotherCaller: a network caller other
// than the node the query names invites nothing.
func TestAdmitJoinRefusesInvitationFromAnotherCaller(t *testing.T) {
	requireInvitationRefused(t, newJoinFixture(t, errDeclined), astral.GenerateIdentity(), astral.OriginNetwork, auth.ErrNotPermitted)
}

// TestAdmitJoinRefusesInvitationFromALocalSession: a local session whose
// caller is the linked swarm node, such as an app that serves a handler for
// that identity, invites nothing; it is refused as any caller other than the
// node or the manager.
func TestAdmitJoinRefusesInvitationFromALocalSession(t *testing.T) {
	for _, origin := range []string{astral.OriginLocal, "", astral.OriginMCP} {
		t.Run("origin "+origin, func(t *testing.T) {
			f := newJoinFixture(t, errDeclined)
			f.routes.linked = f.swarmID
			requireInvitationRefused(t, f, f.swarmID, origin, auth.ErrNotPermitted)
		})
	}
}

// TestAdmitJoinRefusesInvitationFromAnUnlinkedNetworkCaller: a network query
// whose caller is the swarm node, with no link to it, invites nothing; a
// remote bind_http client carries the network origin and its token's identity
// as the caller.
func TestAdmitJoinRefusesInvitationFromAnUnlinkedNetworkCaller(t *testing.T) {
	f := newJoinFixture(t, errDeclined)
	requireInvitationRefused(t, f, f.swarmID, astral.OriginNetwork, auth.ErrNotPermitted)
}

// TestAdmitJoinRefusesInvitationWhenClaimed: a claimed node answers the
// invitation user.ErrAlreadyClaimed.
func TestAdmitJoinRefusesInvitationWhenClaimed(t *testing.T) {
	f := newJoinFixture(t, errDeclined)
	err := f.mod.config.ActiveContract.Set(nil, &auth.SignedContract{Contract: &auth.Contract{Issuer: astral.GenerateIdentity()}})
	if err != nil {
		t.Fatalf("seed active contract: %v", err)
	}
	f.routes.linked = f.swarmID
	requireInvitationRefused(t, f, f.swarmID, astral.OriginNetwork, user.ErrAlreadyClaimed)
}

// TestAdmitJoinRefusesInvitationWhileSilent: a node whose operator chose the
// Silent mode is not adopted.
func TestAdmitJoinRefusesInvitationWhileSilent(t *testing.T) {
	f := newJoinFixture(t, errDeclined)
	f.nearby.mode = nearby.ModeSilent
	f.routes.linked = f.swarmID
	requireInvitationRefused(t, f, f.swarmID, astral.OriginNetwork, auth.ErrNotPermitted)
}

// TestJoinFindsTheSwarmNodeNearby: with no route to the swarm node, user.join
// scans while the swarm node is its join target, so the swarm node's stealth
// hint is recognized; the request leaves once the swarm node resolves, 500 ms
// after the scan, and the target is cleared on return.
func TestJoinFindsTheSwarmNodeNearby(t *testing.T) {
	f := newJoinFixture(t, errDeclined)
	f.unroute(500 * time.Millisecond)

	objs, err := routeJoin(t, f, f.node.id, "", "user.join?node=swarm")
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	if n := f.nearby.scans.Load(); n != 1 {
		t.Fatalf("scanned %d times; want once", n)
	}
	rec := f.nearby.recognized.Load()
	if rec == nil || !rec.NodeID.IsEqual(f.swarmID) || !rec.UserID.IsEqual(f.swarmUser) {
		t.Fatalf("during the join the swarm node's hint was recognized as %+v; want %v of %v", rec, f.swarmID, f.swarmUser)
	}
	routed := <-f.node.routed
	if at := f.routes.routeAt.Load(); at == nil || routed.at.Before(*at) {
		t.Fatalf("request sent at %v, before the swarm node resolved at %v", routed.at, at)
	}
	requireErrorContaining(t, objs, errDeclined.Error())
	if target := f.mod.joinTarget.Load(); target != nil {
		t.Fatalf("the join target is %v after the join; want none", target)
	}
}

// TestJoinWithoutARouteFailsAfterTheWait: when no route appears, user.join
// sends the request after joinWait and answers route not found.
func TestJoinWithoutARouteFailsAfterTheWait(t *testing.T) {
	f := newJoinFixture(t, &auth.SignedContract{})
	f.unroute(-1)

	start := time.Now()
	objs, err := routeJoin(t, f, f.node.id, "", "user.join?node=swarm")
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	routed := <-f.node.routed
	if waited := routed.at.Sub(start); waited < joinWait || waited > joinWait+time.Second {
		t.Fatalf("request sent after %v; want after the %v wait", waited, joinWait)
	}
	requireErrorContaining(t, objs, "route not found")
	if target := f.mod.joinTarget.Load(); target != nil {
		t.Fatalf("the join target is %v after the join; want none", target)
	}
}

// TestJoinWithARouteDoesNotScan: a swarm node that already resolves is joined
// at once, with no scan.
func TestJoinWithARouteDoesNotScan(t *testing.T) {
	f := newJoinFixture(t, errDeclined)

	if _, err := routeJoin(t, f, f.node.id, "", "user.join?node=swarm"); err != nil {
		t.Fatalf("route: %v", err)
	}
	<-f.node.routed
	if n := f.nearby.scans.Load(); n != 0 {
		t.Fatalf("scanned %d times; want none", n)
	}
}

// sessionFixture is the joinSession of an unclaimed node that asks carrier,
// a member of the swarm of userID, to carry it in. Its crypto signs
// as anyone and records each call, and its auth accepts the marker
// signature alone.
type sessionFixture struct {
	s       *joinSession
	crypto  *recordingCrypto
	nodeID  *astral.Identity
	carrier *astral.Identity
	userID  *astral.Identity
}

func newSessionFixture() *sessionFixture {
	f := &sessionFixture{
		crypto:  &recordingCrypto{},
		nodeID:  astral.GenerateIdentity(),
		carrier: astral.GenerateIdentity(),
		userID:  astral.GenerateIdentity(),
	}
	mod := &Module{Deps: Deps{Auth: &indexAuth{}, Crypto: f.crypto}, node: &identityNode{id: f.nodeID}, log: log.New(f.nodeID)}
	mod.bans.Store(&banSet{})
	f.s = &joinSession{mod: mod, carrier: f.carrier}
	return f
}

// membership returns a Membership that issuer signed for subject, for the
// request rid, in force for an hour.
func membership(t *testing.T, issuer, subject *astral.Identity, rid *astral.ObjectID) *auth.SignedContract {
	t.Helper()
	c, err := user.NewMembership(issuer, subject, rid, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return &auth.SignedContract{Contract: c, IssuerSig: validSig(), SubjectSig: validSig()}
}

// proposal returns the carrier's proposal of the contract of m.
func (f *sessionFixture) proposal(m *auth.SignedContract) *user.SignedContractProposal {
	return &user.SignedContractProposal{
		ContractProposal: &user.ContractProposal{Contract: m.Contract, ProposedBy: f.carrier},
		ProposedBySig:    validSig(),
	}
}

// receive passes obj to the session as the next object of the stream.
func (f *sessionFixture) receive(t *testing.T, obj astral.Object) (astral.Object, error) {
	t.Helper()
	return f.s.receive(astral.NewContext(nil), obj)
}

// start passes the session the carrier's membership and a join request the
// carrier carries for the node, as user.carry_join sends them first, and
// returns the ID of the request.
func (f *sessionFixture) start(t *testing.T) *astral.ObjectID {
	t.Helper()
	r := joinRequestAt(f.carrier, f.nodeID, time.Now())
	for _, obj := range []astral.Object{membership(t, f.userID, f.carrier, nil), r} {
		if _, err := f.receive(t, obj); err != nil {
			t.Fatalf("receive a %v: %v", obj.ObjectType(), err)
		}
	}
	return mustID(t, r)
}

// TestJoinRefusesProposalWithWrongIssuerOrPermit: the joiner signs only the
// proposal of a contract its join asks for, issued by the issuer of the
// carrier's membership, to the joiner, for the request the carrier sent. It
// refuses every other proposal, a management contract it did not ask for and
// a contract with a second permit included, and signs nothing for it.
func TestJoinRefusesProposalWithWrongIssuerOrPermit(t *testing.T) {
	cases := []struct {
		name     string
		proposal func(t *testing.T, f *sessionFixture, rid *astral.ObjectID) *auth.SignedContract
	}{
		{"another issuer", func(t *testing.T, f *sessionFixture, rid *astral.ObjectID) *auth.SignedContract {
			return membership(t, astral.GenerateIdentity(), f.nodeID, rid)
		}},
		{"a management contract it did not ask for", func(t *testing.T, f *sessionFixture, rid *astral.ObjectID) *auth.SignedContract {
			m := membership(t, f.userID, f.nodeID, rid)
			m.Permits[0].Action = astral.String8(manageSwarmAction)
			return m
		}},
		{"a second permit", func(t *testing.T, f *sessionFixture, rid *astral.ObjectID) *auth.SignedContract {
			m := membership(t, f.userID, f.nodeID, rid)
			m.Permits = append(m.Permits, &auth.Permit{Action: astral.String8(manageSwarmAction)})
			return m
		}},
		{"a delegable member permit", func(t *testing.T, f *sessionFixture, rid *astral.ObjectID) *auth.SignedContract {
			m := membership(t, f.userID, f.nodeID, rid)
			m.Permits[0].Delegation = 1
			return m
		}},
		{"another subject", func(t *testing.T, f *sessionFixture, rid *astral.ObjectID) *auth.SignedContract {
			return membership(t, f.userID, astral.GenerateIdentity(), rid)
		}},
		{"another request", func(t *testing.T, f *sessionFixture, _ *astral.ObjectID) *auth.SignedContract {
			return membership(t, f.userID, f.nodeID, mustID(t, joinRequestAt(f.carrier, f.nodeID, time.Now())))
		}},
		{"no request", func(t *testing.T, f *sessionFixture, _ *astral.ObjectID) *auth.SignedContract {
			return membership(t, f.userID, f.nodeID, nil)
		}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSessionFixture()
			rid := f.start(t)

			reply, err := f.receive(t, f.proposal(c.proposal(t, f, rid)))
			if !errors.Is(err, usermod.ErrMembershipMismatch) || reply != nil {
				t.Fatalf("receive = %v, %v; want %v", reply, err, usermod.ErrMembershipMismatch)
			}
			if len(f.crypto.calls) != 0 {
				t.Fatalf("signed %d times; want none", len(f.crypto.calls))
			}
		})
	}

	t.Run("before the carrier's membership", func(t *testing.T) {
		f := newSessionFixture()
		r := joinRequestAt(f.carrier, f.nodeID, time.Now())
		if _, err := f.receive(t, r); err != nil {
			t.Fatal(err)
		}
		_, err := f.receive(t, f.proposal(membership(t, f.userID, f.nodeID, mustID(t, r))))
		if !errors.Is(err, usermod.ErrMembershipMismatch) || len(f.crypto.calls) != 0 {
			t.Fatalf("receive = %v after %d signatures; want %v and none", err, len(f.crypto.calls), usermod.ErrMembershipMismatch)
		}
	})
}

// TestJoinSignsOnce: the joiner signs the contract of the proposal it asked
// for once, with its node key, and replies with that signature; a second
// proposal in the stream is refused and signs nothing.
func TestJoinSignsOnce(t *testing.T) {
	f := newSessionFixture()
	rid := f.start(t)
	p := f.proposal(membership(t, f.userID, f.nodeID, rid))

	reply, err := f.receive(t, p)
	if err != nil {
		t.Fatalf("receive the proposal: %v", err)
	}
	if sig, ok := reply.(*crypto.Signature); !ok || !isValidSig(sig) {
		t.Fatalf("replied %v; want the node's signature", reply)
	}
	if len(f.crypto.calls) != 1 {
		t.Fatalf("signed %d times; want once", len(f.crypto.calls))
	}
	call := f.crypto.calls[0]
	if !secp256k1.Identity(call.key).IsEqual(f.nodeID) || call.obj != p.Contract {
		t.Fatalf("signed %v with %v; want the proposed contract with the node key", call.obj, call.key)
	}

	reply, err = f.receive(t, p)
	var unexpected *astral.ErrUnexpectedObject
	if !errors.As(err, &unexpected) || reply != nil {
		t.Fatalf("a second proposal: %v, %v; want an unexpected object", reply, err)
	}
	if len(f.crypto.calls) != 1 {
		t.Fatalf("signed %d times; want once", len(f.crypto.calls))
	}
}

// managementOf returns the management contract of action that issuer signed
// for subject, for the request rid, in force for an hour.
func managementOf(t *testing.T, issuer, subject *astral.Identity, action string, rid *astral.ObjectID) *auth.SignedContract {
	t.Helper()
	c, err := user.NewManagementContract(issuer, subject, action, astral.Time(time.Now().Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	c.RequestID = rid
	return &auth.SignedContract{Contract: c, IssuerSig: validSig(), SubjectSig: validSig()}
}

// TestJoinSignsEachRequestedPower: a joiner that asks for a power signs the
// proposal of its management contract, once, beside the proposal of its
// Membership, and refuses the proposal of a power it did not ask for, of
// another issuer or of another request.
func TestJoinSignsEachRequestedPower(t *testing.T) {
	f := newSessionFixture()
	f.s.powers = []string{manageSwarmAction}
	rid := f.start(t)

	for _, m := range []*auth.SignedContract{
		membership(t, f.userID, f.nodeID, rid),
		managementOf(t, f.userID, f.nodeID, manageSwarmAction, rid),
	} {
		if reply, err := f.receive(t, f.proposal(m)); err != nil || reply == nil {
			t.Fatalf("receive the proposal of %v = %v, %v; want the signature", m.Permits[0].Action, reply, err)
		}
	}
	if len(f.crypto.calls) != 2 {
		t.Fatalf("signed %d times; want twice", len(f.crypto.calls))
	}

	for name, m := range map[string]*auth.SignedContract{
		"a power it asked for, twice": managementOf(t, f.userID, f.nodeID, manageSwarmAction, rid),
		"a power it did not ask for":  managementOf(t, f.userID, f.nodeID, manageUserDataAction, rid),
	} {
		if reply, err := f.receive(t, f.proposal(m)); err == nil || reply != nil {
			t.Fatalf("%s: receive = %v, %v; want a refusal", name, reply, err)
		}
	}
	other := newSessionFixture()
	other.s.powers = []string{manageSwarmAction}
	orid := other.start(t)
	for name, m := range map[string]*auth.SignedContract{
		"another issuer":  managementOf(t, astral.GenerateIdentity(), other.nodeID, manageSwarmAction, orid),
		"another request": managementOf(t, other.userID, other.nodeID, manageSwarmAction, mustID(t, joinRequestAt(other.carrier, other.nodeID, time.Now()))),
	} {
		if reply, err := other.receive(t, other.proposal(m)); !errors.Is(err, usermod.ErrMembershipMismatch) || reply != nil {
			t.Fatalf("%s: receive = %v, %v; want %v", name, reply, err, usermod.ErrMembershipMismatch)
		}
	}
	if len(f.crypto.calls) != 2 || len(other.crypto.calls) != 0 {
		t.Fatalf("signed %d and %d times; want twice and never", len(f.crypto.calls), len(other.crypto.calls))
	}
}

// TestJoinVerifiesHandedOverMembership: the joiner takes the membership the
// carrier hands over only when it is a Membership the issuer of the carrier's
// membership issued to the joiner, both parties signed it, and it is in force;
// a membership of an older request is taken too.
func TestJoinVerifiesHandedOverMembership(t *testing.T) {
	older := mustID(t, joinRequestAt(astral.GenerateIdentity(), astral.GenerateIdentity(), time.Now()))

	t.Run("a Membership", func(t *testing.T) {
		f := newSessionFixture()
		f.start(t)
		m := membership(t, f.userID, f.nodeID, older)
		if _, err := f.receive(t, m); err != nil || f.s.membership != m {
			t.Fatalf("receive = %v, took %v; want the membership taken", err, f.s.membership)
		}
	})

	cases := []struct {
		name       string
		membership func(t *testing.T, f *sessionFixture) *auth.SignedContract
	}{
		{"a management contract", func(t *testing.T, f *sessionFixture) *auth.SignedContract {
			m := membership(t, f.userID, f.nodeID, older)
			m.Permits[0].Action = astral.String8(manageSwarmAction)
			return m
		}},
		{"another issuer", func(t *testing.T, f *sessionFixture) *auth.SignedContract {
			return membership(t, astral.GenerateIdentity(), f.nodeID, older)
		}},
		{"another subject", func(t *testing.T, f *sessionFixture) *auth.SignedContract {
			return membership(t, f.userID, astral.GenerateIdentity(), older)
		}},
		{"a forged issuer signature", func(t *testing.T, f *sessionFixture) *auth.SignedContract {
			m := membership(t, f.userID, f.nodeID, older)
			m.IssuerSig = forgedSig()
			return m
		}},
		{"a forged subject signature", func(t *testing.T, f *sessionFixture) *auth.SignedContract {
			m := membership(t, f.userID, f.nodeID, older)
			m.SubjectSig = forgedSig()
			return m
		}},
		{"expired", func(t *testing.T, f *sessionFixture) *auth.SignedContract {
			m := membership(t, f.userID, f.nodeID, older)
			m.ExpiresAt = astral.Time(time.Now().Add(-time.Minute))
			return m
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSessionFixture()
			f.start(t)
			_, err := f.receive(t, c.membership(t, f))
			if !errors.Is(err, usermod.ErrMembershipMismatch) || f.s.membership != nil {
				t.Fatalf("receive = %v, took %v; want %v and nothing taken", err, f.s.membership, usermod.ErrMembershipMismatch)
			}
		})
	}
}

// TestJoinRefusesCarrierWithoutItsOwnMembership: a carrier whose first
// object is a membership of another node, a contract that is no membership,
// or a membership with a forged signature ends the join.
func TestJoinRefusesCarrierWithoutItsOwnMembership(t *testing.T) {
	cases := []struct {
		name       string
		membership func(t *testing.T, f *sessionFixture) *auth.SignedContract
	}{
		{"another node's", func(t *testing.T, f *sessionFixture) *auth.SignedContract {
			return membership(t, f.userID, astral.GenerateIdentity(), nil)
		}},
		{"no membership", func(t *testing.T, f *sessionFixture) *auth.SignedContract {
			return relayForContract(f.userID, f.carrier)
		}},
		{"forged", func(t *testing.T, f *sessionFixture) *auth.SignedContract {
			m := membership(t, f.userID, f.carrier, nil)
			m.IssuerSig = forgedSig()
			return m
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSessionFixture()
			if _, err := f.receive(t, c.membership(t, f)); !errors.Is(err, usermod.ErrCarrierNotMember) {
				t.Fatalf("receive = %v; want %v", err, usermod.ErrCarrierNotMember)
			}
		})
	}
}

// TestJoinRefusesCarrierOfTheUserThatExpelledThisNode: a node that holds its
// own expulsion by the issuer of the carrier's membership ends the join when
// that membership arrives, and signs nothing; an expulsion by another user
// refuses nothing.
func TestJoinRefusesCarrierOfTheUserThatExpelledThisNode(t *testing.T) {
	ban := func(f *sessionFixture, issuer *astral.Identity) {
		f.s.mod.bans.Store(&banSet{f.nodeID.String(): {sampleSignedValid(issuer, f.nodeID)}})
	}

	f := newSessionFixture()
	ban(f, f.userID)
	_, err := f.receive(t, membership(t, f.userID, f.carrier, nil))
	if !errors.Is(err, user.ErrExpelled) || f.s.issuer != nil {
		t.Fatalf("receive = %v, issuer %v; want %v and no issuer", err, f.s.issuer, user.ErrExpelled)
	}

	f = newSessionFixture()
	ban(f, astral.GenerateIdentity())
	f.start(t)
}

// TestJoinCrashBetweenClaimAndAddRecovered: a joiner that set the membership
// a join handed over as its active contract, and crashed before its store
// held it, adds it at the next start, though its store never held the
// request the membership answers.
func TestJoinCrashBetweenClaimAndAddRecovered(t *testing.T) {
	f := newStoreFixture(t, false)
	userID := astral.GenerateIdentity()
	rid := mustID(t, joinRequestAt(astral.GenerateIdentity(), f.nodeID, time.Now()))
	m := membership(t, userID, f.nodeID, rid)
	// note: the set claim makes before it adds m to the store.
	if err := f.mod.config.ActiveContract.Set(nil, m); err != nil {
		t.Fatalf("set the active contract: %v", err)
	}

	// note: the start that follows loads the store, then passes the stored
	// active contract to onActiveContractChanged.
	f.mod.swarmState = f.mod.newSwarmState(f.files)
	f.mod.loadSwarmState()
	f.mod.onActiveContractChanged(f.mod.ActiveContract())

	id := mustID(t, m)
	if !f.mod.swarmState.Has(id) {
		t.Error("the store lacks the membership")
	}
	if _, err := f.files.Read(nil, swarmstate.Name(*id, m)); err != nil {
		t.Errorf("the files lack the membership: %v", err)
	}
	if f.mod.swarmState.Has(rid) {
		t.Error("the store holds the request; want the membership alone")
	}
}
