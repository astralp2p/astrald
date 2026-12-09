package nearby_test

import (
	"bytes"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/events"
	"github.com/astralp2p/astral-go/api/ip"
	"github.com/astralp2p/astral-go/api/nearby"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	nearbysrc "github.com/astralp2p/astrald/mod/nearby/src"
	"github.com/astralp2p/astrald/mod/objects"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// note: these tests run whole nodes in one process (core/nodetest), with tcp listening on custom
// ports. Ether drops the datagrams of its own host, so a test carries each status from one
// node's nearby to another's (export_test.go) with the loopback address as its source IP.
// Everything after the receive checks is the nodes' own: recognition, the port unseal, the
// endpoint resolver, PeerSeen, the user module's link wake, the tcp dial and the link.

var loopback = ip.IP(net.IPv4(127, 0, 0, 1).To4())

// lanNode is a running node of these tests.
type lanNode struct {
	*nodetest.Node
}

func (n *lanNode) nearby() *nearbysrc.Module {
	return n.Modules().Find("nearby").(*nearbysrc.Module)
}

// endpoints returns the endpoints of peer that the module resolves, as network:address.
func endpoints(t *testing.T, r interface {
	ResolveEndpoints(*astral.Context, *astral.Identity) (<-chan *nodes.EndpointWithTTL, error)
}, peer *astral.Identity) []string {
	t.Helper()
	ch, err := r.ResolveEndpoints(astral.NewContext(nil), peer)
	if err != nil {
		t.Fatalf("resolve endpoints: %v", err)
	}
	var out []string
	for e := range ch {
		out = append(out, e.Endpoint.Network()+":"+e.Endpoint.Address())
	}
	return out
}

func (n *lanNode) nodeEndpoints(t *testing.T, peer *astral.Identity) []string {
	t.Helper()
	return endpoints(t, n.Modules().Find("nodes").(interface {
		ResolveEndpoints(*astral.Context, *astral.Identity) (<-chan *nodes.EndpointWithTTL, error)
	}), peer)
}

// deliver carries one status that from composes now to n, from the loopback address.
func (n *lanNode) deliver(t *testing.T, from *lanNode) *nearby.StatusMessage {
	t.Helper()
	s, err := from.nearby().ComposeStatus()
	if err != nil || s == nil {
		t.Fatalf("compose the status of %v: %v, %v", from.Identity(), s, err)
	}
	if err := n.nearby().DeliverStatus(loopback, s); err != nil {
		t.Fatalf("deliver the status of %v: %v", from.Identity(), err)
	}
	return s
}

func attachment[T astral.Object](s *nearby.StatusMessage) (T, bool) {
	return astral.First[T](s.Attachments.Objects())
}

// holdEachOther gives a and b the membership of each other, as a SwarmState sync leaves two
// nodes of one User: both are claimed from the same words, so the user key anchors the entry
// each adds.
// why: no push carries a contract to a node that holds none of the sender's, so such nodes
// stay apart, and a PeerSeen only wakes the link task of a swarm member (peer_seen.go of
// mod/user).
func holdEachOther(t *testing.T, a, b *lanNode) {
	t.Helper()
	for _, pair := range [][2]*lanNode{{a, b}, {b, a}} {
		holder, held := pair[0], pair[1]
		ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
		_, err := holder.Modules().Find("user").(usermod.Module).SwarmAdd(ctx, contractOf(t, held))
		cancel()
		if err != nil {
			t.Fatalf("%v adds the membership of %v: %v", holder.Identity(), held.Identity(), err)
		}
		nodetest.WaitFor(t, "the held node is in the swarm of the holder", func() bool {
			return holder.InSwarm(held.Identity())
		})
	}
}

// Ticket g6pAQZTYlY criterion 7: two nodes of one User, both claimed with user.bootstrap on
// fresh nodes and so in the owned default Stealth mode, each on a custom tcp port and with no
// endpoint of the other, link from one status of the first: the receiver recognises it,
// unseals its port, resolves it and dials it.
func TestSiblingsOnCustomPortsLinkFromOneStealthStatus(t *testing.T) {
	a, b := runLanNode(t), runLanNode(t)
	words := string(a.Bootstrap("").Mnemonic)
	b.Bootstrap(words)
	holdEachOther(t, a, b)

	if got := b.nodeEndpoints(t, a.Identity()); len(got) != 0 {
		t.Fatalf("before the status, b resolves %v for a; want none", got)
	}

	s := b.deliver(t, a)
	if _, ok := attachment[*nearby.StealthHint](s); !ok {
		t.Fatal("the status of the claimed node a holds no stealth hint")
	}
	if _, ok := attachment[*nearby.SealedPorts](s); !ok {
		t.Fatal("the status of a on a custom port holds no sealed ports")
	}
	if _, ok := attachment[*nearby.ListenPorts](s); ok {
		t.Fatal("the stealth status of a holds plain listen ports")
	}

	want := fmt.Sprintf("tcp:127.0.0.1:%d", a.Port())
	if got := endpoints(t, b.nearby(), a.Identity()); len(got) != 1 || got[0] != want {
		t.Fatalf("b's nearby resolves %v for a; want [%v]", got, want)
	}

	took := nodetest.WaitFor(t, "b links to a", func() bool { return b.IsLinked(a.Identity()) })
	t.Logf("linked %v after the status", took)
}

// Ticket g6pAQZTYlY criterion 8: an unclaimed node, in the default Visible mode on a custom
// tcp port, is adopted by its nearby alias without a typed address; the adopter dials the
// port the status carries.
func TestUnclaimedNodeOnACustomPortIsAdoptedThroughNearby(t *testing.T) {
	owner, fresh := runLanNode(t), runLanNode(t)
	userID := owner.Bootstrap("").Identity

	s := owner.deliver(t, fresh)
	profile, ok := attachment[*nearby.PublicProfile](s)
	if !ok || profile.NodeAlias == "" {
		t.Fatalf("the status of the unclaimed node holds no public profile with an alias")
	}
	lp, ok := attachment[*nearby.ListenPorts](s)
	if !ok || int(lp.TCP) != fresh.Port() {
		t.Fatalf("the Visible status carries %+v; want tcp %v", lp, fresh.Port())
	}

	want := fmt.Sprintf("tcp:127.0.0.1:%d", fresh.Port())
	if got := owner.nodeEndpoints(t, fresh.Identity()); len(got) != 1 || got[0] != want {
		t.Fatalf("the owner resolves %v for the unclaimed node; want [%v]", got, want)
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	signed, err := owner.User(userID).Adopt(ctx, "."+string(profile.NodeAlias))
	if err != nil {
		t.Fatalf("user.adopt .%v: %v", profile.NodeAlias, err)
	}
	if !signed.Subject.IsEqual(fresh.Identity()) || !signed.Issuer.IsEqual(userID) {
		t.Fatalf("adopt signed %v for %v; want %v for %v", signed.Issuer, signed.Subject, userID, fresh.Identity())
	}
	// note: the subject signature comes from user.accept_membership on the unclaimed node,
	// which the owner reaches only at the endpoint nearby resolved.
	if signed.SubjectSig == nil {
		t.Fatal("the adopted node did not sign the contract")
	}
	nodetest.WaitFor(t, "the adopted node holds the user's contract", func() bool {
		return contractOf(t, fresh).Issuer.IsEqual(userID)
	})
}

// Ticket 98SVlhAVHt criterion 5: a fresh node runs user.join toward an owned Stealth node on
// the same LAN, with default modes and no endpoint of it; the swarm node's statuses arrive
// while the join waits, the join recognises them with the target's ID, and the join blocks
// until the user, whose key the swarm node holds, approves the request. The reply is the
// membership, after which user.info names the user.
func TestJoinFindsAStealthSwarmNodeOnTheLAN(t *testing.T) {
	swarm, fresh := runLanNode(t), runLanNode(t)
	userID := swarm.Bootstrap("").Identity

	// note: a status before the join is cached by IP only and resolves nothing.
	fresh.deliver(t, swarm)
	if got := fresh.nodeEndpoints(t, swarm.Identity()); len(got) != 0 {
		t.Fatalf("before the join, the fresh node resolves %v for the swarm node; want none", got)
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		deliverEvery(fresh, swarm, stop)
	}()
	defer func() { close(stop); <-done }()

	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	type joined struct {
		signed *auth.SignedContract
		err    error
	}
	result := make(chan joined, 1)
	go func() {
		signed, err := fresh.User(fresh.Identity()).Join(ctx, swarm.Identity().String(), user.TierMember)
		result <- joined{signed, err}
	}()

	answer, ok := swarm.AnswerAsUser(userID, fresh.Identity(), user.TierMember, true).(*user.ContractSignature)
	if !ok {
		t.Fatalf("the user answered %v; want a signature", answer)
	}
	r := <-result
	if r.err != nil {
		t.Fatalf("user.join %v: %v", swarm.Identity(), r.err)
	}
	if !r.signed.Issuer.IsEqual(userID) || !r.signed.Subject.IsEqual(fresh.Identity()) {
		t.Fatalf("join signed %v for %v; want %v for %v", r.signed.Issuer, r.signed.Subject, userID, fresh.Identity())
	}
	// why: the membership carries the user's answer, so the join waited for it.
	if r.signed.IssuerSig == nil || !bytes.Equal(r.signed.IssuerSig.Data, answer.Sig.Data) {
		t.Fatal("the membership does not carry the signature the user answered with")
	}

	if c := contractOf(t, fresh); !c.Issuer.IsEqual(userID) {
		t.Fatalf("user.info names the user %v; want %v", c.Issuer, userID)
	}
}

// peerSeenLog records the PeerSeen events a node emits, as the user module receives them.
type peerSeenLog struct {
	mu   sync.Mutex
	seen []*nearby.PeerSeen
}

func (l *peerSeenLog) ReceiveObject(drop objects.Drop) error {
	if e, ok := drop.Object().(*events.Event); ok {
		if seen, ok := e.Data.(*nearby.PeerSeen); ok {
			l.mu.Lock()
			l.seen = append(l.seen, seen)
			l.mu.Unlock()
		}
	}
	return nil
}

// of returns the PeerSeen events recorded for node.
func (l *peerSeenLog) of(node *astral.Identity) []*nearby.PeerSeen {
	l.mu.Lock()
	defer l.mu.Unlock()

	var list []*nearby.PeerSeen
	for _, s := range l.seen {
		if s.NodeID.IsEqual(node) {
			list = append(list, s)
		}
	}
	return list
}

// logPeersSeen records the PeerSeen events of n from now on.
func (n *lanNode) logPeersSeen(t *testing.T) *peerSeenLog {
	t.Helper()
	log := &peerSeenLog{}
	if err := n.Modules().Find("objects").(objects.Module).AddReceiver(log); err != nil {
		t.Fatalf("add receiver: %v", err)
	}
	return log
}

// Ticket iKytI7lzu1 criterion 4: a node restarted on a new tcp port at the same IP resolves to
// the new port from its next status, which emits one PeerSeen, and its sibling links to it
// there without a link-task tick. A second status of the restarted node emits none.
//
// note: the sibling's link-task backoff is stopped before the restart, so only a wake can
// relink. a never dials (tcp dial off), so only b's task can link them again.
func TestNodeRestartedOnANewPortIsResolvedAfterItsNextStatus(t *testing.T) {
	a, b := runListenOnlyLanNode(t), runLanNode(t)
	words := string(a.Bootstrap("").Mnemonic)
	b.Bootstrap(words)
	holdEachOther(t, a, b)
	seen := b.logPeersSeen(t)

	oldPort := a.Port()
	b.deliver(t, a)
	nodetest.WaitFor(t, "b links to a", func() bool { return b.IsLinked(a.Identity()) })
	nodetest.WaitFor(t, "b emits PeerSeen for a", func() bool { return len(seen.of(a.Identity())) == 1 })
	// note: a restart before b took a into its swarm would leave b without a link task for a.
	nodetest.WaitFor(t, "a is in b's swarm", func() bool { return b.InSwarm(a.Identity()) })
	// why: with b's link-task backoff stopped, a relink can come only from a wake, so the
	// relink below proves the status woke linking, not a link-task tick.
	b.StopLinkRetryTicks()

	a.Restart()
	if a.Port() == oldPort {
		t.Fatalf("a restarted on port %v again", oldPort)
	}
	nodetest.WaitFor(t, "b's link to the old a closes", func() bool { return !b.IsLinked(a.Identity()) })

	// note: until a status arrives, nearby still resolves the port a listened on.
	if got, want := endpoints(t, b.nearby(), a.Identity()), fmt.Sprintf("tcp:127.0.0.1:%d", oldPort); len(got) != 1 || got[0] != want {
		t.Fatalf("before the status, b's nearby resolves %v for a; want [%v]", got, want)
	}

	// note: a tick would have relinked b within linkRetryMin (1 s) of the failed attempt.
	time.Sleep(1500 * time.Millisecond)
	if b.IsLinked(a.Identity()) {
		t.Fatal("b relinked to the restarted a before its status, with link-task ticks stopped")
	}

	delivered := time.Now()
	b.deliver(t, a)
	want := fmt.Sprintf("tcp:127.0.0.1:%d", a.Port())
	if got := endpoints(t, b.nearby(), a.Identity()); len(got) != 1 || got[0] != want {
		t.Fatalf("after the status, b's nearby resolves %v for a; want [%v]", got, want)
	}
	nodetest.WaitFor(t, "b emits PeerSeen for the port change", func() bool { return len(seen.of(a.Identity())) == 2 })
	nodetest.WaitFor(t, "b links to the restarted a", func() bool { return b.IsLinked(a.Identity()) })
	t.Logf("relinked %v after the status", time.Since(delivered))

	// note: PeerSeen is emitted on its own goroutine, so an event the second status wrongly
	// caused needs a moment to show.
	b.deliver(t, a)
	time.Sleep(300 * time.Millisecond)
	if n := len(seen.of(a.Identity())); n != 2 {
		t.Fatalf("b emitted %d PeerSeen for a after a second status on the same port; want 2 in all", n)
	}
	last := seen.of(a.Identity())[1]
	if !bytes.Equal(last.SourceIP, loopback) {
		t.Fatalf("the PeerSeen of the port change names %v; want %v", last.SourceIP, loopback)
	}
}

// deliverEvery carries a fresh status of from to n every 100 ms until stop closes, as
// periodic statuses and scan replies would.
func deliverEvery(n, from *lanNode, stop <-chan struct{}) {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			if s, err := from.nearby().ComposeStatus(); err == nil && s != nil {
				_ = n.nearby().DeliverStatus(loopback, s)
			}
		}
	}
}

// contractOf returns the contract user.info shows on n, or an empty one.
func contractOf(t *testing.T, n *lanNode) *auth.SignedContract {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	info, err := n.User(n.Identity()).Info(ctx)
	if err != nil || info.Contract == nil || info.Contract.Contract == nil {
		return &auth.SignedContract{Contract: &auth.Contract{}}
	}
	return info.Contract
}

// runLanNode runs a fresh node with tcp on a free port. The node stops when the test ends.
func runLanNode(t *testing.T) *lanNode {
	t.Helper()
	return &lanNode{nodetest.Run(t, lanConfig(""))}
}

// runListenOnlyLanNode runs a fresh node whose tcp does not dial: it never links out, so every
// link of it is dialed by its peer.
func runListenOnlyLanNode(t *testing.T) *lanNode {
	t.Helper()
	return &lanNode{nodetest.Run(t, lanConfig("dial: false\n"))}
}

// lanConfig is the config of a node in these tests with the extra lines of tcp.yaml in tcp.
// user.yaml holds the admission policies of the E2E nodes (tests/lib/nodeconfig.py E2E_USER).
func lanConfig(tcp string) nodetest.Config {
	return nodetest.Config{
		"user":    "policies:\n  swarm_join: accept_all\n  swarm_invite: accept_all\n  contract_accept: accept_all\n",
		"apphost": "",
		"tcp":     tcp,
	}
}
