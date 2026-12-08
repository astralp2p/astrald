package user

import (
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
)

// aliasNode is the local node; it records the caller of each op it routes and
// answers every query with answer.
type aliasNode struct {
	astral.Node
	id     *astral.Identity
	answer astral.Object

	mu      sync.Mutex
	callers map[string]*astral.Identity
}

func (n *aliasNode) Identity() *astral.Identity { return n.id }

// caller returns the caller of the last query routed for op, or nil if none was.
func (n *aliasNode) caller(op string) *astral.Identity {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.callers[op]
}

func (n *aliasNode) RouteQuery(_ *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	op, _ := query.Parse(q.QueryString.String())

	n.mu.Lock()
	if n.callers == nil {
		n.callers = map[string]*astral.Identity{}
	}
	n.callers[op] = q.Caller
	n.mu.Unlock()

	return query.Accept(q, w, func(conn astral.Conn) {
		ch := channel.New(conn)
		defer ch.Close()
		ch.Send(n.answer)
	})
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

	caller := node.caller(user.OpInfo)
	if caller == nil {
		t.Fatal("syncAlias routed no user.info")
	}
	if !caller.IsEqual(node.id) {
		t.Fatalf("user.info asked as %v; want this node %v", caller, node.id)
	}
}
