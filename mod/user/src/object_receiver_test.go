package user

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astrald/mod/user/src/swarmstate"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/events"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	authmod "github.com/astralp2p/astrald/mod/auth"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/scheduler"
)

// effectTimeout bounds the wait for an effect the receiver starts in a goroutine.
const effectTimeout = 5 * time.Second

// quiet is how long a test waits to see that nothing more happens.
const quiet = 200 * time.Millisecond

// absenceWindow is how long a test watches for an asynchronous effect that must not happen.
const absenceWindow = 200 * time.Millisecond

// note: signatures here are markers, not cryptography. A signature is valid when
// its data is validSigData; mod/auth and mod/crypto own the real verification.
const validSigData = "valid"

func validSig() *crypto.Signature {
	return &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16(validSigData)}
}

func forgedSig() *crypto.Signature {
	return &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16("forged")}
}

func isValidSig(sig *crypto.Signature) bool {
	return sig != nil && string(sig.Data) == validSigData
}

// indexAuth is an auth module holding an in-memory contract index. VerifyContract
// checks signature markers; IndexContract appends to the index and skips a
// contract it received before, as contractExists makes the auth module do.
type indexAuth struct {
	authmod.Module

	mu      sync.Mutex
	index   []*auth.SignedContract
	indexed []*auth.SignedContract
	// onIndexed runs after each contract new to the index, as an
	// OnContractIndexed callback does; nil runs nothing.
	onIndexed func(*auth.SignedContract)
}

func (a *indexAuth) VerifyContract(sc *auth.SignedContract) error {
	if !isValidSig(sc.IssuerSig) || !isValidSig(sc.SubjectSig) {
		return errors.New("invalid signature")
	}
	return nil
}

func (a *indexAuth) IndexContract(_ *astral.Context, sc *auth.SignedContract) error {
	if !a.add(sc) || a.onIndexed == nil {
		return nil
	}
	a.onIndexed(sc)
	return nil
}

// add appends sc to the index and reports whether it was new.
func (a *indexAuth) add(sc *auth.SignedContract) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	id, _ := astral.ResolveObjectID(sc)
	for _, held := range a.indexed {
		if heldID, _ := astral.ResolveObjectID(held); id != nil && heldID != nil && *heldID == *id {
			return false
		}
	}
	a.index = append(a.index, sc)
	a.indexed = append(a.indexed, sc)
	return true
}

// seed adds a contract to the index without recording it as received.
func (a *indexAuth) seed(sc *auth.SignedContract) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.index = append(a.index, sc)
}

func (a *indexAuth) received() []*auth.SignedContract {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]*auth.SignedContract(nil), a.indexed...)
}

func (a *indexAuth) SignedContracts() authmod.ContractQueryBuilder {
	return &indexQuery{auth: a}
}

type indexQuery struct {
	auth    *indexAuth
	issuer  *astral.Identity
	subject *astral.Identity
	actions []astral.Object
}

func (q *indexQuery) WithIssuer(id *astral.Identity) authmod.ContractQueryBuilder {
	q.issuer = id
	return q
}

func (q *indexQuery) WithSubject(id *astral.Identity) authmod.ContractQueryBuilder {
	q.subject = id
	return q
}

func (q *indexQuery) WithAction(actions ...astral.Object) authmod.ContractQueryBuilder {
	q.actions = append(q.actions, actions...)
	return q
}

func (q *indexQuery) Find(*astral.Context) (list []*auth.SignedContract, _ error) {
	q.auth.mu.Lock()
	defer q.auth.mu.Unlock()

	for _, sc := range q.auth.index {
		if q.issuer != nil && !sc.Issuer.IsEqual(q.issuer) {
			continue
		}
		if q.subject != nil && !sc.Subject.IsEqual(q.subject) {
			continue
		}
		if !q.permitsAny(sc) {
			continue
		}
		list = append(list, sc)
	}
	return list, nil
}

// permitsAny matches a contract that permits any of the queried actions, as
// the auth index does.
func (q *indexQuery) permitsAny(sc *auth.SignedContract) bool {
	if len(q.actions) == 0 {
		return true
	}
	for _, action := range q.actions {
		if len(sc.HasPermit(action.ObjectType())) > 0 {
			return true
		}
	}
	return false
}

// markerCrypto verifies signature markers for expulsions.
type markerCrypto struct {
	cryptomod.Module
}

func (markerCrypto) Verify(_ *crypto.PublicKey, sig *crypto.Signature, _ crypto.SignableTextObject) error {
	if !isValidSig(sig) {
		return errors.New("invalid signature")
	}
	return nil
}

// endpointSync is a call to UpdateNodeEndpoints.
type endpointSync struct {
	resolver *astral.Identity
	target   *astral.Identity
}

// recordingNodes records endpoint syncs and closed links, and reports a link to
// the linked identities alone.
type recordingNodes struct {
	nodesmod.Module
	syncs chan endpointSync
	// refreshes receives the subject of every RefreshMemberEndpoints call.
	refreshes chan *astral.Identity
	closed    chan *astral.Identity
	linked    []*astral.Identity
	// enforced counts the EnforceLinkPolicy calls.
	enforced atomic.Int32
}

func (n *recordingNodes) IsLinked(id *astral.Identity) bool {
	return slicesContainsIdentity(n.linked, id)
}

func (n *recordingNodes) UpdateNodeEndpoints(_ *astral.Context, resolver, target *astral.Identity) (int, error) {
	n.syncs <- endpointSync{resolver: resolver, target: target}
	return 0, nil
}

func (n *recordingNodes) RefreshMemberEndpoints(subject *astral.Identity) {
	n.refreshes <- subject
}

func (n *recordingNodes) CloseLinks(id *astral.Identity) error {
	n.closed <- id
	return nil
}

// EnforceLinkPolicy counts the enforcement passes.
func (n *recordingNodes) EnforceLinkPolicy() {
	n.enforced.Add(1)
}

func (n *recordingNodes) NewMaintainLinkTask(target *astral.Identity) nodesmod.MaintainLinkTask {
	return newLinkTask(target)
}

// recordingScheduler records scheduled tasks and runs none.
type recordingScheduler struct {
	scheduler.Module
	tasks chan scheduler.Task
}

func (s *recordingScheduler) Schedule(task scheduler.Task, _ ...scheduler.Done) (scheduler.ScheduledTask, error) {
	s.tasks <- task
	return nil, errors.New("recording scheduler runs no tasks")
}

// discardObjects is an objects module that drops every push, so that the push of
// an expulsion to its subject, which the store's hook starts, has somewhere to go.
type discardObjects struct{ objectsmod.Module }

func (discardObjects) Push(*astral.Context, *astral.Identity, astral.Object) error { return nil }

// recordingDrop is an objects.Drop that records its Accept calls.
type recordingDrop struct {
	sender *astral.Identity
	object astral.Object

	mu      sync.Mutex
	accepts []bool
}

func (d *recordingDrop) SenderID() *astral.Identity { return d.sender }
func (d *recordingDrop) Object() astral.Object      { return d.object }

func (d *recordingDrop) Accept(save bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.accepts = append(d.accepts, save)
	return nil
}

func (d *recordingDrop) accepted() []bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]bool(nil), d.accepts...)
}

// receiverFixture is a user module whose dependencies record every effect of
// ReceiveObject. Its SwarmState keeps files in memory, and its ban set is
// built from it.
type receiverFixture struct {
	mod       *Module
	nodeID    *astral.Identity
	userID    *astral.Identity
	auth      *indexAuth
	nodes     *recordingNodes
	scheduler *recordingScheduler
	files     *memFiles
}

// newReceiverFixture builds a module on nodeID. A non-nil userID becomes the current user.
func newReceiverFixture(t *testing.T, userID *astral.Identity) *receiverFixture {
	t.Helper()

	f := &receiverFixture{
		nodeID: astral.GenerateIdentity(),
		userID: userID,
		auth:   &indexAuth{},
		nodes: &recordingNodes{
			syncs:     make(chan endpointSync, 8),
			refreshes: make(chan *astral.Identity, 8),
			closed:    make(chan *astral.Identity, 8),
		},
		scheduler: &recordingScheduler{tasks: make(chan scheduler.Task, 8)},
		files:     newMemFiles(),
	}

	db := testDB(t)
	// note: an sqlite :memory: database is per connection; one connection keeps goroutines on the same database.
	sqlDB, err := db.DB.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	ctx, cancel := astral.NewContext(nil).WithCancel()
	t.Cleanup(cancel)

	f.mod = &Module{
		Deps: Deps{Auth: f.auth, Crypto: markerCrypto{}, Nodes: f.nodes, Objects: discardObjects{}, Scheduler: f.scheduler},
		ctx:  ctx,
		node: &identityNode{id: f.nodeID},
		log:  log.New(f.nodeID),
		db:   db,
		now:  time.Now,
	}

	if userID != nil {
		err = f.mod.config.ActiveContract.Set(nil, &auth.SignedContract{Contract: &auth.Contract{Issuer: userID}})
		if err != nil {
			t.Fatalf("seed active contract: %v", err)
		}
	}
	f.mod.swarmState = f.mod.newSwarmState(f.files)
	f.mod.refreshBans()

	return f
}

// loadEntry writes obj into the fixture's files and loads SwarmState from
// them, as a start loads it, so no hook runs. It reports whether the set
// holds obj: Admit drops an entry it does not accept.
func (f *receiverFixture) loadEntry(obj astral.Object) bool {
	data, err := astral.EncodeBytes(obj, astral.Canonical())
	if err != nil {
		panic(err)
	}
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		panic(err)
	}
	if _, err = f.files.Write(nil, swarmstate.Name(*id, obj), data); err != nil {
		panic(err)
	}
	if err = f.mod.swarmState.Load(f.mod.ctx); err != nil {
		panic(err)
	}
	return f.mod.swarmState.Has(id)
}

// seedBan puts the current user's ban on subject into the fixture's
// SwarmState (loadEntry) and rebuilds the ban set.
func (f *receiverFixture) seedBan(subject *astral.Identity) *user.SignedExpulsion {
	ban := sampleSignedValid(f.userID, subject)
	if !f.loadEntry(ban) {
		panic("the swarm state refused the ban")
	}
	f.mod.refreshBans()
	return ban
}

// seedContract adds sc to the auth index without recording it as received
// (indexAuth.seed) and to the fixture's SwarmState (loadEntry), as a contract
// that entered through SwarmState. It reports whether the set holds sc.
//
// why both: the readers of the members and the powers read the set, and the
// auth walk reads the index, so a fixture holds the contract where each looks.
func (f *receiverFixture) seedContract(sc *auth.SignedContract) bool {
	f.auth.seed(sc)
	return f.loadEntry(sc)
}

// addSibling seeds (seedContract) a Membership from the current user for a
// new node and returns the node.
func (f *receiverFixture) addSibling() *astral.Identity {
	sibling := astral.GenerateIdentity()
	f.seedMember(sibling)
	return sibling
}

// seedMember seeds (seedContract) a Membership from the current user for
// node.
func (f *receiverFixture) seedMember(node *astral.Identity) {
	if !f.seedContract(nodeContract(f.userID, node)) {
		panic("the swarm state refused the membership")
	}
}

// requireNoEffect fails when ReceiveObject indexed, accepted, synced or scheduled anything.
func (f *receiverFixture) requireNoEffect(t *testing.T, drop *recordingDrop) {
	t.Helper()

	if n := len(f.auth.received()); n != 0 {
		t.Errorf("indexed %d contracts; want none", n)
	}
	if a := drop.accepted(); len(a) != 0 {
		t.Errorf("accepted the drop %v; want no Accept call", a)
	}
	select {
	case s := <-f.nodes.syncs:
		t.Errorf("synced endpoints of %v; want none", s.target)
	case id := <-f.nodes.refreshes:
		t.Errorf("refreshed endpoints of %v; want none", id)
	case task := <-f.scheduler.tasks:
		t.Errorf("scheduled %v; want nothing", task)
	case id := <-f.nodes.closed:
		t.Errorf("closed links to %v; want none", id)
	default:
	}
}

func contractWith(issuer, subject *astral.Identity, actions ...string) *auth.SignedContract {
	contract := &auth.Contract{
		Issuer:    issuer,
		Subject:   subject,
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}
	for _, action := range actions {
		contract.Permits = append(contract.Permits, &auth.Permit{Action: astral.String8(action)})
	}

	return &auth.SignedContract{Contract: contract, IssuerSig: validSig(), SubjectSig: validSig()}
}

func nodeContract(issuer, subject *astral.Identity) *auth.SignedContract {
	return contractWith(issuer, subject, user.MemberAction{}.ObjectType())
}

// hostedAppContract returns the contract that makes host the host of app.
// The hosted_app contract: Issuer host, Subject app.
func hostedAppContract(host, app *astral.Identity) *auth.SignedContract {
	return contractWith(host, app, apphost.HostedAppAction{}.ObjectType())
}

// mailboxHostingContract returns the contract under which host hosts the
// mailbox of mailbox: Issuer host, Subject mailbox, one host_mailbox permit.
func mailboxHostingContract(host, mailbox *astral.Identity) *auth.SignedContract {
	return contractWith(host, mailbox, messaging.HostMailboxAction{}.ObjectType())
}

// TestPushedSignedContractIsRejected: a contract reaches a node through
// SwarmState alone. Each contract below passed the receiver while contracts
// were pushed: it is valid, and it is a membership of the current user or the
// hosted_app contract of a member, pushed by its issuer, by a sibling or by a
// stranger. The receiver now takes none: it indexes, saves, pulls and
// schedules nothing, and SwarmState gains no entry.
func TestPushedSignedContractIsRejected(t *testing.T) {
	type push struct {
		sender   *astral.Identity
		contract *auth.SignedContract
	}

	cases := map[string]func(f *receiverFixture) push{
		"a membership from a sibling": func(f *receiverFixture) push {
			return push{f.addSibling(), nodeContract(f.userID, astral.GenerateIdentity())}
		},
		"a membership from a stranger": func(f *receiverFixture) push {
			return push{astral.GenerateIdentity(), nodeContract(f.userID, astral.GenerateIdentity())}
		},
		"a hosted_app contract from its host": func(f *receiverFixture) push {
			host := f.addSibling()
			return push{host, hostedAppContract(host, astral.GenerateIdentity())}
		},
		"a hosted_app contract forwarded by a sibling": func(f *receiverFixture) push {
			return push{f.addSibling(), hostedAppContract(f.addSibling(), astral.GenerateIdentity())}
		},
	}
	cases["a membership from its subject"] = func(f *receiverFixture) push {
		subject := astral.GenerateIdentity()
		return push{subject, nodeContract(f.userID, subject)}
	}

	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			f := newReceiverFixture(t, astral.GenerateIdentity())
			p := build(f)
			// note: build seeds its siblings in SwarmState.
			before := f.mod.swarmState.Head()

			drop := &recordingDrop{sender: p.sender, object: p.contract}
			if err := f.mod.ReceiveObject(drop); err != nil {
				t.Fatalf("ReceiveObject: %v", err)
			}

			time.Sleep(absenceWindow)
			f.requireNoEffect(t, drop)
			if head := f.mod.swarmState.Head(); head != before {
				t.Fatalf("the swarm state holds %d entries; want the %d seeded", head, before)
			}
		})
	}
}

// TestNewMemberEndpointsPulledOnAdd: the member-added hook pulls the endpoints
// of a member the swarm gains, as the pull a pushed contract started did. A
// linked member answers for itself first-hand. Any other member is asked of the
// linked members in turn until one holds its endpoints, and its link task then
// links at once. This node pulls none for itself.
func TestNewMemberEndpointsPulledOnAdd(t *testing.T) {
	t.Run("a linked member refreshes first-hand", func(t *testing.T) {
		f := newSwarmSyncFixture(t)
		member := f.linkedPeer(t)
		f.seedMember(member.identity)

		f.receiveEvent(t, &user.SwarmMemberJoined{NodeID: member.identity})

		requireEventually(t, "a first-hand refresh of the member", func() bool {
			got := f.links.refreshes()
			return len(got) == 1 && got[0].IsEqual(member.identity)
		})
		time.Sleep(absenceWindow)
		if got := f.links.refreshes(); len(got) != 1 {
			t.Fatalf("refreshed %v; want the member once", got)
		}
		if got := f.links.pulls(); len(got) != 0 {
			t.Fatalf("pulled %v; a linked member is refreshed, not asked of the others", got)
		}
	})

	t.Run("an unlinked member is asked of the linked members until one holds it", func(t *testing.T) {
		f := newSwarmSyncFixture(t)
		linked := []*swarmPeer{f.linkedPeer(t), f.linkedPeer(t), f.linkedPeer(t)}
		for _, p := range linked {
			f.seedMember(p.identity)
		}
		offline := f.addUnlinkedMember()
		joined := f.addUnlinkedMember()
		task := newLinkTask(joined)
		f.mod.addSibling(joined, func() {}, task.Wake)
		f.links.holdEndpoints(linked[1].identity)

		f.receiveEvent(t, &user.SwarmMemberJoined{NodeID: joined})

		requireWoken(t, task, effectTimeout)
		time.Sleep(absenceWindow)
		pulls := f.links.pulls()
		if len(pulls) == 0 || !pulls[len(pulls)-1].resolver.IsEqual(linked[1].identity) {
			t.Fatalf("pulled %v; want the pulls to end at the member that holds the endpoints", pulls)
		}
		seen := map[string]bool{}
		for _, pull := range pulls {
			switch {
			case !pull.target.IsEqual(joined):
				t.Fatalf("pulled the endpoints of %v; want %v", pull.target, joined)
			case pull.resolver.IsEqual(offline), pull.resolver.IsEqual(f.nodeID), pull.resolver.IsEqual(joined):
				t.Fatalf("asked %v; want a linked member", pull.resolver)
			case seen[pull.resolver.String()]:
				t.Fatalf("asked %v twice", pull.resolver)
			}
			seen[pull.resolver.String()] = true
		}
		if got := f.links.refreshes(); len(got) != 0 {
			t.Fatalf("refreshed %v; an unlinked member answers no pull for itself", got)
		}
	})

	t.Run("an unlinked member no linked member holds is asked of each, and nothing wakes", func(t *testing.T) {
		f := newSwarmSyncFixture(t)
		linked := []*swarmPeer{f.linkedPeer(t), f.linkedPeer(t)}
		for _, p := range linked {
			f.seedMember(p.identity)
		}
		joined := f.addUnlinkedMember()
		task := newLinkTask(joined)
		f.mod.addSibling(joined, func() {}, task.Wake)

		f.receiveEvent(t, &user.SwarmMemberJoined{NodeID: joined})

		requireEventually(t, "a pull from each linked member", func() bool {
			return len(f.links.pulls()) == len(linked)
		})
		time.Sleep(absenceWindow)
		if got := f.links.pulls(); len(got) != len(linked) {
			t.Fatalf("pulled %v; want one pull from each linked member", got)
		}
		select {
		case <-task.woken:
			t.Fatal("woke the link task of a member that no one holds endpoints of")
		default:
		}
	})

	t.Run("this node pulls nothing for itself", func(t *testing.T) {
		f := newSwarmSyncFixture(t)
		member := f.linkedPeer(t)
		f.seedMember(member.identity)

		f.receiveEvent(t, &user.SwarmMemberJoined{NodeID: f.nodeID})

		time.Sleep(absenceWindow)
		if got := f.links.refreshes(); len(got) != 0 {
			t.Fatalf("refreshed %v; want none", got)
		}
		if got := f.links.pulls(); len(got) != 0 {
			t.Fatalf("pulled %v; want none", got)
		}
	})
}

// addUnlinkedMember makes a new node a member of the fixture's swarm and
// returns it. The fixture holds no link to it.
func (f *swarmSyncFixture) addUnlinkedMember() *astral.Identity {
	member := astral.GenerateIdentity()
	f.seedMember(member)
	return member
}

// requireEventually fails unless cond holds within effectTimeout.
func requireEventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(effectTimeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("no %v within %v", what, effectTimeout)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// recordingPusher records the target of every push.
type recordingPusher struct {
	objectsmod.Module

	mu      sync.Mutex
	targets []*astral.Identity
}

func (p *recordingPusher) Push(_ *astral.Context, target *astral.Identity, _ astral.Object) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.targets = append(p.targets, target)
	return nil
}

func (p *recordingPusher) pushed() []*astral.Identity {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]*astral.Identity(nil), p.targets...)
}

// TestReceiverAcceptsOnlyOwnExpulsion: a pushed ban that names this node,
// issued by the current user and signed by the user, enters SwarmState and
// makes the node leave the swarm. A ban of another node, a ban from another
// identity, a forged ban and a ban the node gets without a user change
// nothing: a member gets the bans of the others from SwarmState.
func TestReceiverAcceptsOnlyOwnExpulsion(t *testing.T) {
	t.Run("this node's own, from the current user", func(t *testing.T) {
		f := newReceiverFixture(t, astral.GenerateIdentity())
		ban := sampleSignedValid(f.userID, f.nodeID)

		drop := &recordingDrop{sender: astral.GenerateIdentity(), object: ban}
		if err := f.mod.ReceiveObject(drop); err != nil {
			t.Fatalf("ReceiveObject: %v", err)
		}

		if a := drop.accepted(); len(a) != 1 || !a[0] {
			t.Fatalf("Accept calls %v; want one Accept(true)", a)
		}
		if !f.mod.swarmState.Has(mustID(t, ban)) {
			t.Fatal("the swarm state lacks the pushed ban")
		}
		if f.mod.ActiveContract() != nil {
			t.Fatal("the expelled node keeps its active contract")
		}
	})

	refused := map[string]func(f *receiverFixture) *user.SignedExpulsion{
		"another node's, from the current user": func(f *receiverFixture) *user.SignedExpulsion {
			return sampleSignedValid(f.userID, astral.GenerateIdentity())
		},
		"this node's own, from another identity": func(f *receiverFixture) *user.SignedExpulsion {
			return sampleSignedValid(astral.GenerateIdentity(), f.nodeID)
		},
		"this node's own, with a forged signature": func(f *receiverFixture) *user.SignedExpulsion {
			return sampleSigned(f.userID, f.nodeID)
		},
	}
	for name, ban := range refused {
		t.Run(name, func(t *testing.T) {
			f := newReceiverFixture(t, astral.GenerateIdentity())
			requireRefusedBan(t, f, ban(f))
		})
	}

	t.Run("this node's own, without a user", func(t *testing.T) {
		f := newReceiverFixture(t, nil)
		requireRefusedBan(t, f, sampleSignedValid(astral.GenerateIdentity(), f.nodeID))
	})
}

// requireRefusedBan pushes ban to the fixture and fails unless the receiver
// refused it with no effect and kept it out of SwarmState.
func requireRefusedBan(t *testing.T, f *receiverFixture, ban *user.SignedExpulsion) {
	t.Helper()
	drop := &recordingDrop{sender: astral.GenerateIdentity(), object: ban}
	if err := f.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}
	f.requireNoEffect(t, drop)
	if head := f.mod.swarmState.Head(); head != 0 {
		t.Fatalf("the swarm state holds %d entries; want none", head)
	}
	if f.mod.isExpelled(ban.Issuer, ban.Subject) {
		t.Fatal("a refused ban entered the ban set")
	}
}

// TestReceiveLinkCreatedEventRequiresLocalSender covers the event branch: a link
// event to a sibling is recorded in linkedPeers only when this node sent it.
func TestReceiveLinkCreatedEventRequiresLocalSender(t *testing.T) {
	linkEvent := func(remote *astral.Identity) *events.Event {
		return &events.Event{
			ID:   astral.NewNonce(),
			Data: &nodes.LinkCreatedEvent{RemoteIdentity: remote, LinkCount: 1},
		}
	}

	t.Run("from another node", func(t *testing.T) {
		f := newReceiverFixture(t, astral.GenerateIdentity())
		sibling := f.addSibling()

		event := linkEvent(sibling)
		// the claimed source is not the sender
		event.SourceID = f.nodeID

		drop := &recordingDrop{sender: sibling, object: event}
		if err := f.mod.ReceiveObject(drop); err != nil {
			t.Fatalf("ReceiveObject: %v", err)
		}

		f.requireNoEffect(t, drop)
	})

	t.Run("from this node", func(t *testing.T) {
		f := newReceiverFixture(t, astral.GenerateIdentity())
		sibling := f.addSibling()

		drop := &recordingDrop{sender: f.nodeID, object: linkEvent(sibling)}
		if err := f.mod.ReceiveObject(drop); err != nil {
			t.Fatalf("ReceiveObject: %v", err)
		}

		if _, ok := f.mod.linkedPeers.Get(sibling.String()); !ok {
			t.Fatal("a local link event to a sibling did not record the link")
		}
	})
}

// TestReceiveLinkClosedLeavesNoEffect covers the LinkClosedEvent branch: a
// local event that leaves links to a sibling, leaves none, concerns a node
// outside the swarm, or comes from another node has no effect; the swarm
// follows SwarmState, which syncs no sibling after a partial close.
func TestReceiveLinkClosedLeavesNoEffect(t *testing.T) {
	cases := []struct {
		name      string
		sibling   bool
		linkCount uint8
		local     bool
	}{
		{"one link left to a sibling", true, 1, true},
		{"no link left to a sibling", true, 0, true},
		{"one link left to a non-member", false, 1, true},
		{"from another node", true, 1, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newReceiverFixture(t, astral.GenerateIdentity())
			remote := astral.GenerateIdentity()
			if tc.sibling {
				remote = f.addSibling()
			}
			sender := remote
			if tc.local {
				sender = f.nodeID
			}

			event := &events.Event{
				ID:       astral.NewNonce(),
				SourceID: f.nodeID,
				Data:     &nodes.LinkClosedEvent{RemoteIdentity: remote, LinkCount: astral.Uint8(tc.linkCount)},
			}
			drop := &recordingDrop{sender: sender, object: event}
			if err := f.mod.ReceiveObject(drop); err != nil {
				t.Fatalf("ReceiveObject: %v", err)
			}

			time.Sleep(absenceWindow)
			f.requireNoEffect(t, drop)
		})
	}
}

// TestEndpointsUpdatedEventWakesSiblingDuringBackoff (criterion 4): a local
// EndpointsUpdatedEvent for a sibling wakes its link task at once; the same
// event from another node or for another node does not.
// note: that a woken task ends its backoff wait and dials is mod/nodes
// TestMaintainLinkTaskWakeDuringBackoff.
func TestEndpointsUpdatedEventWakesSiblingDuringBackoff(t *testing.T) {
	cases := []struct {
		name  string
		local bool
		other bool
		wakes bool
	}{
		{"local event for the sibling", true, false, true},
		{"event from another node", false, false, false},
		{"local event for another node", true, true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newReceiverFixture(t, astral.GenerateIdentity())
			target := astral.GenerateIdentity()
			task := newLinkTask(target)
			f.mod.addSibling(target, func() {}, task.Wake)

			sender := f.mod.node.Identity()
			if !tc.local {
				sender = target
			}
			named := target
			if tc.other {
				named = astral.GenerateIdentity()
			}

			event := &events.Event{
				ID:       astral.NewNonce(),
				SourceID: f.mod.node.Identity(),
				Data:     &nodes.EndpointsUpdatedEvent{Identity: named},
			}
			if err := f.mod.ReceiveObject(&recordingDrop{sender: sender, object: event}); err != nil {
				t.Fatalf("ReceiveObject: %v", err)
			}

			if tc.wakes {
				requireWoken(t, task, wakeBound)
				return
			}
			select {
			case <-task.woken:
				t.Fatal("the link task was woken; want the backoff to hold")
			case <-time.After(wakeBound):
			}
		})
	}
}
