package user

import (
	"errors"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// syncSteps is the ordered record of every step a sync took with the remote node.
type syncSteps struct {
	mu    sync.Mutex
	steps []string
}

func (s *syncSteps) add(step string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps = append(s.steps, step)
}

func (s *syncSteps) list() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.steps...)
}

// stepPusher is an objects module that records each push as a step named by the
// object's kind.
type stepPusher struct {
	objectsmod.Module
	steps *syncSteps
	kind  func(astral.Object) string
}

func (p *stepPusher) Push(_ *astral.Context, _ *astral.Identity, obj astral.Object) error {
	p.steps.add("push " + p.kind(obj))
	return nil
}

// stepNode is the local node; it records each query it routes as a step named by
// the op, records the caller of each op, and answers every query with an empty
// user.info. A non-nil refusal answers every query instead.
type stepNode struct {
	astral.Node
	id      *astral.Identity
	steps   *syncSteps
	refusal astral.Error

	mu      sync.Mutex
	callers map[string]*astral.Identity
}

func (n *stepNode) Identity() *astral.Identity { return n.id }

// caller returns the caller of the last query routed for op, or nil if none was.
func (n *stepNode) caller(op string) *astral.Identity {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.callers[op]
}

func (n *stepNode) RouteQuery(_ *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	op, _ := query.Parse(q.QueryString.String())
	n.steps.add("query " + op)

	n.mu.Lock()
	if n.callers == nil {
		n.callers = map[string]*astral.Identity{}
	}
	n.callers[op] = q.Caller
	n.mu.Unlock()

	var answer astral.Object = &user.Info{}
	if n.refusal != nil {
		answer = n.refusal
	}

	return query.Accept(q, w, func(conn astral.Conn) {
		ch := channel.New(conn)
		defer ch.Close()
		ch.Send(answer)
	})
}

// syncFixture is a node of user U holding its active contract, one sibling's
// contract, the relay contract of one app it hosts, and one ban. Each push is a
// step named by what the pushed object is.
type syncFixture struct {
	mod   *Module
	steps *syncSteps
}

func newSyncFixture(t *testing.T, ctx *astral.Context) *syncFixture {
	t.Helper()

	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	active := nodeContract(userID, nodeID)
	sibling := nodeContract(userID, astral.GenerateIdentity())
	app := relayForContract(astral.GenerateIdentity(), nodeID)
	names := map[astral.Object]string{active: "active contract", sibling: "sibling contract", app: "app contract"}

	index := &indexAuth{}
	for _, sc := range []*auth.SignedContract{active, sibling, app} {
		index.seed(sc)
	}

	f := &syncFixture{steps: &syncSteps{}}
	kind := func(obj astral.Object) string {
		if name, ok := names[obj]; ok {
			return name
		}
		if _, ok := obj.(*user.SignedExpulsion); ok {
			return "expulsion"
		}
		return obj.ObjectType()
	}
	f.mod = &Module{
		Deps: Deps{Auth: index, Objects: &stepPusher{steps: f.steps, kind: kind}},
		ctx:  ctx,
		node: &stepNode{id: nodeID, steps: f.steps},
		log:  log.New(nodeID),
		db:   testDB(t),
	}
	if err := f.mod.config.ActiveContract.Set(nil, active); err != nil {
		t.Fatalf("seed active contract: %v", err)
	}
	if err := f.mod.db.StoreExpulsion(sampleSigned(userID, astral.GenerateIdentity())); err != nil {
		t.Fatalf("store expulsion: %v", err)
	}
	return f
}

// TestSyncNodesTaskPushesTheContractFirst: a sync pushes this node's active
// contract, then the bans, then the sibling contracts, and only then queries the
// remote node as this node for the alias, asks it for its relay digest and pushes
// the app contracts. The step node answers the digest query with a
// user.info, which is no digest, so the app contract is pushed.
func TestSyncNodesTaskPushesTheContractFirst(t *testing.T) {
	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()
	f := newSyncFixture(t, ctx)

	if err := f.mod.NewSyncNodesTask(astral.GenerateIdentity()).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	want := []string{
		"push active contract",
		"push expulsion",
		"push sibling contract",
		"query " + user.OpInfo,
		"query " + relayDigestOp,
		"push app contract",
	}
	if got := f.steps.list(); !slices.Equal(got, want) {
		t.Fatalf("sync steps %q; want %q", got, want)
	}
}

// TestSyncAliasReportsARefusal: an error_message the remote node answers to
// user.info reads as its refusal, not as a protocol error.
func TestSyncAliasReportsARefusal(t *testing.T) {
	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()
	f := newSyncFixture(t, ctx)
	f.mod.node.(*stepNode).refusal = auth.ErrNotPermitted

	err := f.mod.syncAlias(ctx, astral.GenerateIdentity())
	if err == nil || err.Error() != "refused: "+auth.ErrNotPermitted.Error() || !errors.Is(err, auth.ErrNotPermitted) {
		t.Fatalf("syncAlias answered %v; want the remote node's refusal", err)
	}
}

// TestSyncAliasAsksAsTheNode: syncAlias routes user.info with this node as the
// caller, not the user; a member does not relay as the user, so the peer's
// SeeSwarm admits the query by this node's membership.
func TestSyncAliasAsksAsTheNode(t *testing.T) {
	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()
	f := newSyncFixture(t, ctx)
	node := f.mod.node.(*stepNode)

	if err := f.mod.syncAlias(ctx, astral.GenerateIdentity()); err != nil {
		t.Fatalf("syncAlias: %v", err)
	}

	caller := node.caller(user.OpInfo)
	if caller == nil {
		t.Fatal("syncAlias routed no user.info")
	}
	if !caller.IsEqual(node.id) {
		t.Fatalf("user.info asked as %v; want this node %v", caller, node.id)
	}
}
