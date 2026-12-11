package user

import (
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	dirmod "github.com/astralp2p/astrald/mod/dir"
)

// aliasNode is the local node; it records the caller of each query it routes
// and answers a query with answer, after refusing the first refusals queries.
type aliasNode struct {
	astral.Node
	id     *astral.Identity
	answer astral.Object

	mu       sync.Mutex
	refusals int
	callers  []*astral.Identity
}

func (n *aliasNode) Identity() *astral.Identity { return n.id }

func (n *aliasNode) RouteQuery(_ *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	n.mu.Lock()
	n.callers = append(n.callers, q.Caller)
	answer := n.answer
	if n.refusals > 0 {
		n.refusals--
		answer = auth.ErrNotPermitted
	}
	n.mu.Unlock()

	return query.Accept(q, w, func(conn astral.Conn) {
		ch := channel.New(conn)
		defer ch.Close()
		ch.Send(answer)
	})
}

// asked returns the callers of the queries routed so far.
func (n *aliasNode) asked() []*astral.Identity {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]*astral.Identity(nil), n.callers...)
}

// recordingDir is a dir module that records the aliases set and names no one.
type recordingDir struct {
	dirmod.Module

	mu      sync.Mutex
	aliases map[string]string
}

func (d *recordingDir) DisplayName(*astral.Identity) string { return "" }

func (d *recordingDir) SetAlias(id *astral.Identity, alias string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.aliases == nil {
		d.aliases = map[string]string{}
	}
	d.aliases[id.String()] = alias
	return nil
}

func (d *recordingDir) aliasOf(id *astral.Identity) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.aliases[id.String()]
}

// newAliasModule returns the module of a node that holds a user's active
// contract; its node answers every query with answer.
func newAliasModule(t *testing.T, answer astral.Object) (*Module, *aliasNode) {
	t.Helper()

	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	node := &aliasNode{id: nodeID, answer: answer}
	mod := &Module{node: node, log: log.New(nodeID)}

	// note: the tree.Value is unbound in tests, so Set updates its local cache and
	// ActiveContract() reads it back.
	active := &auth.SignedContract{Contract: &auth.Contract{Issuer: userID, Subject: nodeID}}
	if err := mod.config.ActiveContract.Set(nil, active); err != nil {
		t.Fatalf("seed active contract: %v", err)
	}
	return mod, node
}

// TestSyncAliasReportsARefusal: an error_message the remote node answers to
// user.info reads as its refusal, not as a protocol error.
func TestSyncAliasReportsARefusal(t *testing.T) {
	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()
	mod, _ := newAliasModule(t, auth.ErrNotPermitted)

	err := mod.syncAlias(ctx, astral.GenerateIdentity())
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
	mod, node := newAliasModule(t, &user.Info{})

	if err := mod.syncAlias(ctx, astral.GenerateIdentity()); err != nil {
		t.Fatalf("syncAlias: %v", err)
	}

	requireAskedAsNode(t, node)
}

// requireAskedAsNode fails unless node routed one user.info, asked as node itself.
func requireAskedAsNode(t *testing.T, node *aliasNode) {
	t.Helper()
	callers := node.asked()
	if len(callers) != 1 {
		t.Fatalf("routed %d queries; want one user.info", len(callers))
	}
	if !callers[0].IsEqual(node.id) {
		t.Fatalf("user.info asked as %v; want this node %v", callers[0], node.id)
	}
}

// aliasFixture is a swarmSyncFixture whose node routes user.info to node and
// whose dir records the aliases it is given.
type aliasFixture struct {
	*swarmSyncFixture
	node *aliasNode
	dir  *recordingDir
}

func newAliasFixture(t *testing.T, answer astral.Object) *aliasFixture {
	t.Helper()
	f := &aliasFixture{swarmSyncFixture: newSwarmSyncFixture(t), dir: &recordingDir{}}
	f.node = &aliasNode{id: f.nodeID, answer: answer}
	f.mod.node = f.node
	f.mod.Dir = f.dir
	return f
}

// requireAlias waits until the dir holds alias for id.
func (f *aliasFixture) requireAlias(t *testing.T, id *astral.Identity, alias string) {
	t.Helper()
	deadline := time.Now().Add(effectTimeout)
	for f.dir.aliasOf(id) != alias {
		if time.Now().After(deadline) {
			t.Fatalf("the alias of %v is %q; want %q", id, f.dir.aliasOf(id), alias)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestAliasPulledOnMemberAdded: a member the swarm gains has its alias pulled
// with a user.info that this node asks as itself (#657); this node, a member
// itself, is not asked.
func TestAliasPulledOnMemberAdded(t *testing.T) {
	f := newAliasFixture(t, &user.Info{NodeAlias: "kitchen"})
	member := f.linkedPeer(t)

	f.receiveEvent(t, &user.SwarmMemberJoined{NodeID: f.nodeID})
	time.Sleep(absenceWindow)
	if asked := f.node.asked(); len(asked) != 0 {
		t.Fatalf("asked %v for the alias of this node; want no query", asked)
	}

	f.receiveEvent(t, &user.SwarmMemberJoined{NodeID: member.identity})
	f.requireAlias(t, member.identity, "kitchen")
	requireAskedAsNode(t, f.node)
}

// TestAliasPulledAgainWhenTheMemberRefuses: a member that refuses user.info
// because it does not hold the membership of this node yet is asked again after
// a backoff that doubles, and its alias is set once it answers.
func TestAliasPulledAgainWhenTheMemberRefuses(t *testing.T) {
	f := newAliasFixture(t, &user.Info{NodeAlias: "kitchen"})
	f.node.refusals = 2
	member := f.linkedPeer(t)

	f.receiveEvent(t, &user.SwarmMemberJoined{NodeID: member.identity})
	for _, want := range []time.Duration{swarmRetryFirst, 2 * swarmRetryFirst} {
		if got := f.clock.wait(t); got != want {
			t.Fatalf("waited %v before the next pull; want %v", got, want)
		}
		f.clock.step(t)
	}

	f.requireAlias(t, member.identity, "kitchen")
	if asked := f.node.asked(); len(asked) != 3 {
		t.Fatalf("asked %d times; want the two refused pulls and the answered one", len(asked))
	}
}

// TestAliasPullsAreBounded: a member that refuses every pull is asked aliasPulls
// times and then left.
func TestAliasPullsAreBounded(t *testing.T) {
	f := newAliasFixture(t, &user.Info{NodeAlias: "kitchen"})
	f.node.refusals = 2 * aliasPulls
	member := f.linkedPeer(t)

	f.receiveEvent(t, &user.SwarmMemberJoined{NodeID: member.identity})
	for range aliasPulls - 1 {
		f.clock.wait(t)
		f.clock.step(t)
	}

	f.requireNoWait(t)
	if asked := f.node.asked(); len(asked) != aliasPulls {
		t.Fatalf("asked %d times; want %d", len(asked), aliasPulls)
	}
	if alias := f.dir.aliasOf(member.identity); alias != "" {
		t.Fatalf("set the alias %q of a member that refused every pull", alias)
	}
}

// withholdingNode is the local node; it accepts every query and never
// answers it, and signals routed at each user.info.
type withholdingNode struct {
	astral.Node
	id     *astral.Identity
	routed chan struct{}
}

func (n *withholdingNode) Identity() *astral.Identity { return n.id }

func (n *withholdingNode) RouteQuery(_ *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	if strings.HasPrefix(q.QueryString.String(), user.OpInfo) {
		select {
		case n.routed <- struct{}{}:
		default:
		}
	}
	return withheldSession{answers: w}, nil
}

// withheldSession discards what the caller writes. Its Close ends answers,
// the caller's read side, as the close of a mux session does
// (mod/nodes/src/mux.go RouteQuery).
type withheldSession struct{ answers io.WriteCloser }

func (s withheldSession) Write(p []byte) (int, error) { return len(p), nil }
func (s withheldSession) Close() error                { return s.answers.Close() }

// TestAliasPullEndsAtTheStopWhileTheMemberWithholdsItsAnswer: a member that
// accepts user.info and never answers holds the alias pull in its receive;
// the module's stop ends the receive and returns, with no link closed.
func TestAliasPullEndsAtTheStopWhileTheMemberWithholdsItsAnswer(t *testing.T) {
	f := newSwarmSyncFixture(t)
	node := &withholdingNode{id: f.nodeID, routed: make(chan struct{}, 1)}
	f.mod.node = node
	member := f.linkedPeer(t)
	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()
	f.mod.ctx = ctx

	f.receiveEvent(t, &user.SwarmMemberJoined{NodeID: member.identity})
	select {
	case <-node.routed:
	case <-time.After(effectTimeout):
		t.Fatal("the joined event asked no user.info")
	}

	cancel()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		f.mod.stop()
	}()
	select {
	case <-stopped:
	case <-time.After(effectTimeout):
		t.Fatal("the module did not stop while the member withholds its user.info answer")
	}
}
