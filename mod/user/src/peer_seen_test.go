package user

import (
	"net"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/events"
	"github.com/astralp2p/astral-go/api/ip"
	"github.com/astralp2p/astral-go/api/nearby"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/scheduler"
)

// wakeBound is how soon a sighting must wake a sibling's link task.
const wakeBound = time.Second

// linkNodes is a nodes module that reports the identities set linked as linked
// and hands out link tasks that record their wakes.
type linkNodes struct {
	nodesmod.Module

	mu     sync.Mutex
	linked map[string]bool
	// refreshed lists the subject of every RefreshMemberEndpoints call.
	refreshed []*astral.Identity
	// pulled lists every UpdateNodeEndpoints call; a resolver in holders
	// answers that it stored one endpoint, any other that it stored none.
	pulled  []endpointSync
	holders map[string]bool
}

func newLinkNodes() *linkNodes {
	return &linkNodes{linked: make(map[string]bool)}
}

func (n *linkNodes) setLinked(id *astral.Identity, linked bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.linked[id.String()] = linked
}

// holdEndpoints makes resolver answer every pull with one stored endpoint.
func (n *linkNodes) holdEndpoints(resolver *astral.Identity) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.holders == nil {
		n.holders = make(map[string]bool)
	}
	n.holders[resolver.String()] = true
}

func (n *linkNodes) UpdateNodeEndpoints(_ *astral.Context, resolver, target *astral.Identity) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.pulled = append(n.pulled, endpointSync{resolver: resolver, target: target})
	if n.holders[resolver.String()] {
		return 1, nil
	}
	return 0, nil
}

func (n *linkNodes) RefreshMemberEndpoints(subject *astral.Identity) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.refreshed = append(n.refreshed, subject)
}

// refreshes returns the subjects of the RefreshMemberEndpoints calls so far.
func (n *linkNodes) refreshes() []*astral.Identity {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]*astral.Identity(nil), n.refreshed...)
}

// pulls returns the UpdateNodeEndpoints calls so far.
func (n *linkNodes) pulls() []endpointSync {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]endpointSync(nil), n.pulled...)
}

func (n *linkNodes) IsLinked(id *astral.Identity) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.linked[id.String()]
}

func (n *linkNodes) NewMaintainLinkTask(target *astral.Identity) nodesmod.MaintainLinkTask {
	return newLinkTask(target)
}

// linkTask is the link task the fake nodes modules hand out: it records its
// target and each Wake, and its Run returns at once.
type linkTask struct {
	Target *astral.Identity
	woken  chan struct{}
}

func newLinkTask(target *astral.Identity) *linkTask {
	return &linkTask{Target: target, woken: make(chan struct{}, 8)}
}

func (t *linkTask) String() string { return "nodes.maintain_link" }

func (t *linkTask) Run(*astral.Context) error { return nil }

func (t *linkTask) Wake() {
	select {
	case t.woken <- struct{}{}:
	default:
	}
}

// requireWoken waits up to bound for a Wake of task.
func requireWoken(t *testing.T, task *linkTask, bound time.Duration) {
	t.Helper()
	select {
	case <-task.woken:
	case <-time.After(bound):
		t.Fatalf("the link task of %v was not woken within %v", task.Target, bound)
	}
}

// failingPusher is an objects module that fails the test on any push.
type failingPusher struct {
	objectsmod.Module
	t *testing.T
}

func (p *failingPusher) Push(_ *astral.Context, target *astral.Identity, obj astral.Object) error {
	p.t.Errorf("pushed %v to %v", obj, target)
	return nil
}

// nearbyFixture is node nodeID of user userID, holding its active contract.
// peerID is a node of the user that is no swarm member here yet. Its objects
// module fails the test on a push, and its node panics on a query (identityNode),
// so a PeerSeen that pushes or reads a contract does not pass.
type nearbyFixture struct {
	mod       *Module
	nodeID    *astral.Identity
	userID    *astral.Identity
	peerID    *astral.Identity
	auth      *indexAuth
	nodes     *linkNodes
	scheduler *recordingScheduler
}

func newNearbyFixture(t *testing.T) *nearbyFixture {
	t.Helper()

	f := &nearbyFixture{
		nodeID:    astral.GenerateIdentity(),
		userID:    astral.GenerateIdentity(),
		peerID:    astral.GenerateIdentity(),
		auth:      &indexAuth{},
		nodes:     newLinkNodes(),
		scheduler: &recordingScheduler{tasks: make(chan scheduler.Task, 8)},
	}

	ready := make(chan struct{})
	close(ready)

	f.mod = &Module{
		Deps:       Deps{Auth: f.auth, Nodes: f.nodes, Objects: &failingPusher{t: t}, Scheduler: f.scheduler},
		ready:      ready,
		node:       &identityNode{id: f.nodeID},
		log:        log.New(f.nodeID),
		db:         singleConnDB(t),
		swarmState: bareStore(),
	}
	if err := f.mod.config.ActiveContract.Set(nil, nodeContract(f.userID, f.nodeID)); err != nil {
		t.Fatalf("seed active contract: %v", err)
	}
	f.mod.refreshBans()
	return f
}

// singleConnDB is testDB on one connection, so goroutines share its :memory: database.
func singleConnDB(t *testing.T) *DB {
	t.Helper()

	db := testDB(t)
	sqlDB, err := db.DB.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	return db
}

// seen is the PeerSeen of node of user.
func (f *nearbyFixture) seen(node, user *astral.Identity) *nearby.PeerSeen {
	return &nearby.PeerSeen{NodeID: node, UserID: user, Via: nearby.ViaHint, SourceIP: ip.IP(net.IPv4(192, 168, 1, 7))}
}

// addMember indexes a node contract from the user for node, making node a swarm member.
func (f *nearbyFixture) addMember(node *astral.Identity) {
	f.auth.seed(nodeContract(f.userID, node))
}

// requireNothingScheduled fails when the fixture scheduled a task.
func (f *nearbyFixture) requireNothingScheduled(t *testing.T) {
	t.Helper()

	select {
	case task := <-f.scheduler.tasks:
		t.Fatalf("scheduled %v; want nothing", task)
	default:
	}
}

// TestPeerSeenIgnores: a node acts on no PeerSeen of a node that is not of its
// user, of itself, of an expelled node or of a linked sibling, nor on any
// PeerSeen while it has no user.
func TestPeerSeenIgnores(t *testing.T) {
	cases := []struct {
		name  string
		event func(t *testing.T, f *nearbyFixture) *nearby.PeerSeen
	}{
		{"no user here", func(t *testing.T, f *nearbyFixture) *nearby.PeerSeen {
			if err := f.mod.config.ActiveContract.Clear(nil); err != nil {
				t.Fatalf("clear: %v", err)
			}
			return f.seen(f.peerID, f.userID)
		}},
		{"another user", func(_ *testing.T, f *nearbyFixture) *nearby.PeerSeen {
			return f.seen(f.peerID, astral.GenerateIdentity())
		}},
		{"no user", func(_ *testing.T, f *nearbyFixture) *nearby.PeerSeen { return f.seen(f.peerID, nil) }},
		{"zero user", func(_ *testing.T, f *nearbyFixture) *nearby.PeerSeen { return f.seen(f.peerID, &astral.Identity{}) }},
		{"this node", func(_ *testing.T, f *nearbyFixture) *nearby.PeerSeen { return f.seen(f.nodeID, f.userID) }},
		{"zero node", func(_ *testing.T, f *nearbyFixture) *nearby.PeerSeen { return f.seen(&astral.Identity{}, f.userID) }},
		{"expelled node", func(t *testing.T, f *nearbyFixture) *nearby.PeerSeen {
			f.addMember(f.peerID)
			seedBans(t, f.mod, sampleSigned(f.userID, f.peerID))
			return f.seen(f.peerID, f.userID)
		}},
		{"linked sibling", func(t *testing.T, f *nearbyFixture) *nearby.PeerSeen {
			f.addMember(f.peerID)
			f.nodes.setLinked(f.peerID, true)
			f.mod.addSibling(f.peerID, func() {}, func() { t.Error("woke the link task of a linked sibling") })
			return f.seen(f.peerID, f.userID)
		}},
		{"no event", func(*testing.T, *nearbyFixture) *nearby.PeerSeen { return nil }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			f := newNearbyFixture(t)
			f.mod.onPeerSeen(tt.event(t, f))
			f.requireNothingScheduled(t)
		})
	}
}

// TestNearbyPeerSeenWakesLinkTaskForKnownMembersOnly: a swarm member seen
// nearby that is not linked wakes its link task; a node of the user that is no
// member wakes nothing, and nothing is pushed or scheduled for it.
func TestNearbyPeerSeenWakesLinkTaskForKnownMembersOnly(t *testing.T) {
	f := newNearbyFixture(t)
	f.addMember(f.peerID)
	member := newLinkTask(f.peerID)
	f.mod.addSibling(f.peerID, func() {}, member.Wake)

	stranger := astral.GenerateIdentity()
	strangerTask := newLinkTask(stranger)
	f.mod.addSibling(stranger, func() {}, strangerTask.Wake)

	f.mod.onPeerSeen(f.seen(stranger, f.userID))
	f.mod.onPeerSeen(f.seen(f.peerID, f.userID))

	requireWoken(t, member, wakeBound)
	select {
	case <-strangerTask.woken:
		t.Fatalf("woke the link task of %v, which is no swarm member", stranger)
	default:
	}
	f.requireNothingScheduled(t)
}

// TestPeerSeenOfUnknownNodeDoesNothing: a node of the user that is no swarm
// member pushes no contract, reads none and starts no link task, however often
// it is seen.
func TestPeerSeenOfUnknownNodeDoesNothing(t *testing.T) {
	f := newNearbyFixture(t)

	for range 3 {
		f.mod.onPeerSeen(f.seen(f.peerID, f.userID))
	}

	// note: a push fails the test in failingPusher, and a query panics in identityNode.
	f.requireNothingScheduled(t)
}

// TestPeerSeenStartsALinkTask: a swarm member seen nearby without a link task
// gets one.
func TestPeerSeenStartsALinkTask(t *testing.T) {
	f := newNearbyFixture(t)
	f.addMember(f.peerID)

	f.mod.onPeerSeen(f.seen(f.peerID, f.userID))

	select {
	case task := <-f.scheduler.tasks:
		link, ok := task.(*linkTask)
		if !ok || !link.Target.IsEqual(f.peerID) {
			t.Fatalf("scheduled %v; want a link task of the peer", task)
		}
	default:
		t.Fatal("scheduled no link task")
	}
}

// TestReceivePeerSeenEvent: a PeerSeen event that this node sent wakes the link
// task of the member it names; one that another node sent wakes none.
func TestReceivePeerSeenEvent(t *testing.T) {
	f := newNearbyFixture(t)
	f.addMember(f.peerID)
	task := newLinkTask(f.peerID)
	f.mod.addSibling(f.peerID, func() {}, task.Wake)

	foreign := &recordingDrop{sender: astral.GenerateIdentity(), object: &events.Event{Data: f.seen(f.peerID, f.userID)}}
	if err := f.mod.ReceiveObject(foreign); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}
	// note: the foreign event started no goroutine, so a short wait suffices to catch a leak.
	select {
	case <-task.woken:
		t.Fatal("a forged PeerSeen woke the link task")
	case <-time.After(100 * time.Millisecond):
	}

	local := &recordingDrop{sender: f.nodeID, object: &events.Event{Data: f.seen(f.peerID, f.userID)}}
	if err := f.mod.ReceiveObject(local); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}
	requireWoken(t, task, effectTimeout)
}

// TestSiblingSeenNearbyLinksDuringBackoff: a swarm member seen nearby while its
// link task waits out a backoff wakes that task within wakeBound of the event.
// note: that a woken task dials at once is mod/nodes TestMaintainLinkTaskWakeDuringBackoff.
func TestSiblingSeenNearbyLinksDuringBackoff(t *testing.T) {
	f := newNearbyFixture(t)
	f.addMember(f.peerID)
	task := newLinkTask(f.peerID)
	f.mod.addSibling(f.peerID, func() {}, task.Wake)

	f.mod.onPeerSeen(f.seen(f.peerID, f.userID))

	requireWoken(t, task, wakeBound)
}

// keepScheduler records every scheduled task and keeps it scheduled without running it.
type keepScheduler struct {
	scheduler.Module
	tasks chan scheduler.Task
}

func (s *keepScheduler) Schedule(task scheduler.Task, _ ...scheduler.Done) (scheduler.ScheduledTask, error) {
	s.tasks <- task
	return keptTask{}, nil
}

// keptTask is a scheduled task that never runs.
type keptTask struct {
	scheduler.ScheduledTask
}

func (keptTask) Cancel() {}

// TestSiblingLinkerRegistersTheTaskWake: the link task the sibling linker
// starts for a member is the one a PeerSeen of that member wakes.
func TestSiblingLinkerRegistersTheTaskWake(t *testing.T) {
	f := newNearbyFixture(t)
	f.addMember(f.peerID)
	sched := &keepScheduler{tasks: make(chan scheduler.Task, 4)}
	f.mod.Scheduler = sched

	f.mod.runSiblingLinker()
	var link *linkTask
	select {
	case task := <-sched.tasks:
		link, _ = task.(*linkTask)
	default:
	}
	if link == nil || !link.Target.IsEqual(f.peerID) {
		t.Fatal("the sibling linker started no link task for the member")
	}

	f.mod.onPeerSeen(f.seen(f.peerID, f.userID))

	select {
	case <-link.woken:
	default:
		t.Fatal("the PeerSeen did not wake the member's link task")
	}
}

// TestPeerSeenWaitsForReady: a PeerSeen received before the module is ready
// wakes the link task of the member once the module is ready.
func TestPeerSeenWaitsForReady(t *testing.T) {
	f := newNearbyFixture(t)
	f.addMember(f.peerID)
	task := newLinkTask(f.peerID)
	f.mod.addSibling(f.peerID, func() {}, task.Wake)
	ready := make(chan struct{})
	f.mod.ready = ready

	drop := &recordingDrop{sender: f.nodeID, object: &events.Event{Data: f.seen(f.peerID, f.userID)}}
	if err := f.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}
	select {
	case <-task.woken:
		t.Fatal("woke the link task before the module was ready")
	case <-time.After(100 * time.Millisecond):
	}

	close(ready)
	requireWoken(t, task, effectTimeout)
}

// gateScheduler records every scheduled task on scheduled and holds each
// Schedule call until release closes.
type gateScheduler struct {
	scheduler.Module
	scheduled chan scheduler.Task
	release   chan struct{}
}

func (s *gateScheduler) Schedule(task scheduler.Task, _ ...scheduler.Done) (scheduler.ScheduledTask, error) {
	s.scheduled <- task
	<-s.release
	return keptTask{}, nil
}

// TestConcurrentPeerSeenStartsOneLinkTask: two PeerSeen events of a member
// without a link task, handled at once, start one link task.
func TestConcurrentPeerSeenStartsOneLinkTask(t *testing.T) {
	f := newNearbyFixture(t)
	f.addMember(f.peerID)
	sched := &gateScheduler{scheduled: make(chan scheduler.Task, 4), release: make(chan struct{})}
	f.mod.Scheduler = sched

	first, second := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(first)
		f.mod.onPeerSeen(f.seen(f.peerID, f.userID))
	}()
	<-sched.scheduled
	go func() {
		defer close(second)
		f.mod.onPeerSeen(f.seen(f.peerID, f.userID))
	}()

	select {
	case task := <-sched.scheduled:
		t.Errorf("scheduled %v while the first link task was being registered", task)
	case <-time.After(100 * time.Millisecond):
	}
	close(sched.release)
	<-first
	<-second

	if n := len(sched.scheduled); n != 0 {
		t.Fatalf("scheduled %v more link tasks; want one in all", n)
	}
}
