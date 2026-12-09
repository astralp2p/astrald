package user

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/events"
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

// seedBan puts the current user's ban on subject into the fixture's
// SwarmState as a start loads it, so no hook runs, and rebuilds the ban set.
func (f *receiverFixture) seedBan(subject *astral.Identity) *user.SignedExpulsion {
	ban := sampleSignedValid(f.userID, subject)
	data, err := astral.EncodeBytes(ban, astral.Canonical())
	if err != nil {
		panic(err)
	}
	id, err := astral.ResolveObjectID(ban)
	if err != nil {
		panic(err)
	}
	if _, err = f.files.Write(nil, id.String(), data); err != nil {
		panic(err)
	}
	if err = f.mod.swarmState.Load(f.mod.ctx); err != nil {
		panic(err)
	}
	if !f.mod.swarmState.Has(id) {
		panic("the swarm state refused the ban")
	}
	f.mod.refreshBans()
	return ban
}

// addSibling indexes a node contract from the current user for a new node and returns the node.
func (f *receiverFixture) addSibling() *astral.Identity {
	sibling := astral.GenerateIdentity()
	f.auth.seed(nodeContract(f.userID, sibling))
	return sibling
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
	return contractWith(issuer, subject, user.TierMember.Action())
}

func relayForContract(issuer, subject *astral.Identity) *auth.SignedContract {
	return contractWith(issuer, subject, nodes.RelayForAction{}.ObjectType())
}

// TestReceiveSignedContractRejects covers every refused contract: each is pushed by
// a swarm sibling, which the replaced rule admitted for any contract, and each
// must leave no index entry, no persistence, no endpoint sync and no sibling link.
func TestReceiveSignedContractRejects(t *testing.T) {
	cases := []struct {
		name     string
		noUser   bool
		contract func(f *receiverFixture, sender *astral.Identity) *auth.SignedContract
	}{
		{"node contract without a current user", true, func(f *receiverFixture, _ *astral.Identity) *auth.SignedContract {
			return nodeContract(astral.GenerateIdentity(), astral.GenerateIdentity())
		}},
		{"node contract from another user", false, func(f *receiverFixture, _ *astral.Identity) *auth.SignedContract {
			return nodeContract(astral.GenerateIdentity(), astral.GenerateIdentity())
		}},
		{"node contract issued by a sibling", false, func(f *receiverFixture, sender *astral.Identity) *auth.SignedContract {
			return nodeContract(sender, astral.GenerateIdentity())
		}},
		{"node contract without the issuer signature", false, func(f *receiverFixture, _ *astral.Identity) *auth.SignedContract {
			sc := nodeContract(f.userID, astral.GenerateIdentity())
			sc.IssuerSig = nil
			return sc
		}},
		{"node contract without the subject signature", false, func(f *receiverFixture, _ *astral.Identity) *auth.SignedContract {
			sc := nodeContract(f.userID, astral.GenerateIdentity())
			sc.SubjectSig = nil
			return sc
		}},
		{"node contract with a forged signature", false, func(f *receiverFixture, _ *astral.Identity) *auth.SignedContract {
			sc := nodeContract(f.userID, astral.GenerateIdentity())
			sc.SubjectSig = forgedSig()
			return sc
		}},
		{"expired node contract", false, func(f *receiverFixture, _ *astral.Identity) *auth.SignedContract {
			sc := nodeContract(f.userID, astral.GenerateIdentity())
			sc.ExpiresAt = astral.Time(time.Now().Add(-time.Minute))
			return sc
		}},
		{"node contract for an expelled subject", false, func(f *receiverFixture, _ *astral.Identity) *auth.SignedContract {
			subject := astral.GenerateIdentity()
			f.seedBan(subject)
			return nodeContract(f.userID, subject)
		}},
		{"node contract without a subject", false, func(f *receiverFixture, _ *astral.Identity) *auth.SignedContract {
			return nodeContract(f.userID, nil)
		}},
		{"signed contract without a contract", false, func(f *receiverFixture, _ *astral.Identity) *auth.SignedContract {
			return &auth.SignedContract{IssuerSig: validSig(), SubjectSig: validSig()}
		}},
		{"contract from the user granting another action", false, func(f *receiverFixture, _ *astral.Identity) *auth.SignedContract {
			return contractWith(f.userID, astral.GenerateIdentity(), auth.SeeObjectsAction{}.ObjectType())
		}},
		{"relay-for contract with another permit", false, func(f *receiverFixture, sender *astral.Identity) *auth.SignedContract {
			return contractWith(astral.GenerateIdentity(), sender, nodes.RelayForAction{}.ObjectType(), auth.SeeObjectsAction{}.ObjectType())
		}},
		{"relay-for contract for a subject outside the swarm", false, func(f *receiverFixture, _ *astral.Identity) *auth.SignedContract {
			return relayForContract(astral.GenerateIdentity(), astral.GenerateIdentity())
		}},
		{"relay-for contract for an expelled subject", false, func(f *receiverFixture, _ *astral.Identity) *auth.SignedContract {
			return relayForContract(astral.GenerateIdentity(), f.expelSibling())
		}},
		{"relay-for contract with a forged signature", false, func(f *receiverFixture, sender *astral.Identity) *auth.SignedContract {
			sc := relayForContract(astral.GenerateIdentity(), sender)
			sc.IssuerSig = forgedSig()
			return sc
		}},
		{"expired relay-for contract", false, func(f *receiverFixture, sender *astral.Identity) *auth.SignedContract {
			sc := relayForContract(astral.GenerateIdentity(), sender)
			sc.ExpiresAt = astral.Time(time.Now().Add(-time.Minute))
			return sc
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var userID *astral.Identity
			if !tc.noUser {
				userID = astral.GenerateIdentity()
			}
			f := newReceiverFixture(t, userID)

			sender := astral.GenerateIdentity()
			if userID != nil {
				f.auth.seed(nodeContract(userID, sender))
			}

			drop := &recordingDrop{sender: sender, object: tc.contract(f, sender)}
			if err := f.mod.ReceiveObject(drop); err != nil {
				t.Fatalf("ReceiveObject: %v", err)
			}

			f.requireNoEffect(t, drop)
		})
	}
}

// TestReceiveRelayForContractRequiresSiblingSender covers the sender half of the
// relay-for rule: a contract for a member's app is refused while its sender is
// not in the local swarm.
func TestReceiveRelayForContractRequiresSiblingSender(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())

	stranger := astral.GenerateIdentity()
	drop := &recordingDrop{sender: stranger, object: relayForContract(astral.GenerateIdentity(), f.addSibling())}

	if err := f.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}

	f.requireNoEffect(t, drop)
}

// TestReceiveNodeContractAdmitsUnknownSubject covers the valid node contract: its
// subject is in no swarm yet and a third node delivers it. The contract is indexed
// and saved, the subject's endpoints are synced through the sender, and the
// sibling linker starts maintaining a link to the subject.
func TestReceiveNodeContractAdmitsUnknownSubject(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)

	relay := astral.GenerateIdentity()
	subject := astral.GenerateIdentity()
	signed := nodeContract(userID, subject)

	drop := &recordingDrop{sender: relay, object: signed}
	if err := f.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}

	if got := f.auth.received(); len(got) != 1 || got[0] != signed {
		t.Fatalf("indexed %d contracts; want the pushed node contract", len(got))
	}

	if a := drop.accepted(); len(a) != 1 || !a[0] {
		t.Fatalf("Accept calls %v; want one Accept(true)", a)
	}

	select {
	case s := <-f.nodes.syncs:
		if !s.resolver.IsEqual(relay) || !s.target.IsEqual(subject) {
			t.Fatalf("synced endpoints of %v through %v; want %v through %v", s.target, s.resolver, subject, relay)
		}
	case <-time.After(effectTimeout):
		t.Fatal("subject endpoints were never synced")
	}

	select {
	case task := <-f.scheduler.tasks:
		link, ok := task.(*linkTask)
		if !ok || !link.Target.IsEqual(subject) {
			t.Fatalf("scheduled %v; want a link maintained to the subject %v", task, subject)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the sibling linker scheduled nothing for the new subject")
	}
}

// TestReceiveNodeContractFromSubjectRefreshesFirstHand (EP5 criterion 1, the
// user half): a node contract pushed by its own subject, as user.introduce does
// before the subject is a member, refreshes the subject's endpoints first-hand
// once, through RefreshMemberEndpoints, which forwards the notice to the linked
// siblings (mod/nodes TestRefreshMemberEndpointsForwardsToLinkedSiblings). The
// contract starts no pull through the sender.
func TestReceiveNodeContractFromSubjectRefreshesFirstHand(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)

	subject := astral.GenerateIdentity()
	drop := &recordingDrop{sender: subject, object: nodeContract(userID, subject)}
	if err := f.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}

	select {
	case id := <-f.nodes.refreshes:
		if !id.IsEqual(subject) {
			t.Fatalf("refreshed endpoints of %v; want the subject %v", id, subject)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the subject's endpoints were never refreshed first-hand")
	}

	select {
	case task := <-f.scheduler.tasks:
		if link, ok := task.(*linkTask); !ok || !link.Target.IsEqual(subject) {
			t.Fatalf("scheduled %v; want a link maintained to the subject %v", task, subject)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the sibling linker scheduled nothing for the new subject")
	}

	time.Sleep(absenceWindow)
	select {
	case s := <-f.nodes.syncs:
		t.Fatalf("synced endpoints of %v through %v; a pull from the subject is RefreshMemberEndpoints alone", s.target, s.resolver)
	case id := <-f.nodes.refreshes:
		t.Fatalf("refreshed endpoints of %v twice; want once", id)
	default:
	}
}

// swarmPusher delivers a push to the receiver of the fixture that owns the target
// node, as a push over a stable link does, and records every target.
type swarmPusher struct {
	objectsmod.Module
	sender  *astral.Identity
	members map[string]*receiverFixture

	mu      sync.Mutex
	targets []*astral.Identity
}

func (p *swarmPusher) Push(_ *astral.Context, target *astral.Identity, obj astral.Object) error {
	p.mu.Lock()
	p.targets = append(p.targets, target)
	p.mu.Unlock()

	member, ok := p.members[target.String()]
	if !ok {
		return nil
	}
	return member.mod.ReceiveObject(&recordingDrop{sender: p.sender, object: obj})
}

func (p *swarmPusher) pushed() []*astral.Identity {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]*astral.Identity(nil), p.targets...)
}

// holdsContractFor reports whether f indexed a node contract for subject.
func (f *receiverFixture) holdsContractFor(subject *astral.Identity) bool {
	return slices.ContainsFunc(f.auth.received(), func(sc *auth.SignedContract) bool {
		return sc.Subject.IsEqual(subject)
	})
}

// TestReceiveNewMemberContractReachesSiblingsBeforeTheNotice (EP5, introduce
// path): a new member's own contract is pushed to the linked siblings before
// the first-hand notice is forwarded. A sibling accepts the notice only for a
// member it lists (mod/nodes acceptsEndpointsChanged), and without this push it
// holds no contract for the new member when the notice arrives. The new member
// itself, which the notice never goes to, is not sent its own contract.
func TestReceiveNewMemberContractReachesSiblingsBeforeTheNotice(t *testing.T) {
	userID := astral.GenerateIdentity()
	a := newReceiverFixture(t, userID)
	b := newReceiverFixture(t, userID)
	c := newReceiverFixture(t, userID)
	subject := astral.GenerateIdentity()

	a.auth.seed(nodeContract(userID, b.nodeID))
	a.auth.seed(nodeContract(userID, c.nodeID))
	a.nodes.linked = []*astral.Identity{b.nodeID, c.nodeID, subject}

	pusher := &swarmPusher{
		sender: a.nodeID,
		members: map[string]*receiverFixture{
			b.nodeID.String(): b,
			c.nodeID.String(): c,
		},
	}
	a.mod.Objects = pusher

	drop := &recordingDrop{sender: subject, object: nodeContract(userID, subject)}
	if err := a.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}

	select {
	case id := <-a.nodes.refreshes:
		if !id.IsEqual(subject) {
			t.Fatalf("refreshed endpoints of %v; want the subject %v", id, subject)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the subject's endpoints were never refreshed first-hand")
	}

	// note: the refresh forwards the notice, so every sibling must hold the contract by now.
	for name, sib := range map[string]*receiverFixture{"b": b, "c": c} {
		if !sib.holdsContractFor(subject) {
			t.Errorf("sibling %s holds no contract for the new member when the notice is forwarded; it would reject the notice", name)
		}
	}

	for _, target := range pusher.pushed() {
		if target.IsEqual(subject) {
			t.Errorf("pushed the new member its own contract")
		}
	}
	if n := len(pusher.pushed()); n != 2 {
		t.Errorf("pushed the contract %d times; want once per linked sibling (2)", n)
	}
}

// TestReceiveHeldNodeContractFromSubjectForwardsNothing (EP5, nit): a node
// contract from its subject that the node already holds, as a link-time contract
// push and the periodic sibling sync repeat, is not a join. It pulls the
// subject's endpoints as before and neither pushes the contract to the siblings
// nor forwards a notice.
func TestReceiveHeldNodeContractFromSubjectForwardsNothing(t *testing.T) {
	userID := astral.GenerateIdentity()
	a := newReceiverFixture(t, userID)
	sibling := a.addSibling()
	subject := a.addSibling()
	a.nodes.linked = []*astral.Identity{sibling, subject}

	pusher := &swarmPusher{sender: a.nodeID, members: map[string]*receiverFixture{}}
	a.mod.Objects = pusher

	drop := &recordingDrop{sender: subject, object: nodeContract(userID, subject)}
	if err := a.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}

	select {
	case s := <-a.nodes.syncs:
		if !s.resolver.IsEqual(subject) || !s.target.IsEqual(subject) {
			t.Fatalf("synced endpoints of %v through %v; want the subject's through itself", s.target, s.resolver)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the subject's endpoints were never pulled")
	}

	time.Sleep(absenceWindow)
	select {
	case id := <-a.nodes.refreshes:
		t.Fatalf("refreshed endpoints of %v first-hand; a held contract is not a join", id)
	default:
	}
	if n := len(pusher.pushed()); n != 0 {
		t.Fatalf("pushed %d objects to the siblings; want none", n)
	}
}

// TestReceiveNodeContractFromOtherSenderForwardsNothing (EP5 criterion 2): a
// node contract pushed by a sender that is not its subject pulls the subject's
// endpoints from the sender, as before, and refreshes nothing first-hand.
func TestReceiveNodeContractFromOtherSenderForwardsNothing(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)

	sender := f.addSibling()
	subject := astral.GenerateIdentity()
	drop := &recordingDrop{sender: sender, object: nodeContract(userID, subject)}
	if err := f.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}

	select {
	case s := <-f.nodes.syncs:
		if !s.resolver.IsEqual(sender) || !s.target.IsEqual(subject) {
			t.Fatalf("synced endpoints of %v through %v; want %v through %v", s.target, s.resolver, subject, sender)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the subject's endpoints were never pulled from the sender")
	}

	time.Sleep(absenceWindow)
	select {
	case id := <-f.nodes.refreshes:
		t.Fatalf("refreshed endpoints of %v first-hand; a sender that is not the subject forwards nothing", id)
	default:
	}
}

// TestReceiveRelayForContractFromSibling covers the valid relay-for contract: the
// caller proof a sibling pushes for an app it hosts is indexed and saved, and
// starts no endpoint sync and no sibling link.
func TestReceiveRelayForContractFromSibling(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())

	sibling := f.addSibling()
	signed := relayForContract(astral.GenerateIdentity(), sibling)

	drop := &recordingDrop{sender: sibling, object: signed}
	if err := f.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}

	if got := f.auth.received(); len(got) != 1 || got[0] != signed {
		t.Fatalf("indexed %d contracts; want the pushed relay-for contract", len(got))
	}

	if a := drop.accepted(); len(a) != 1 || !a[0] {
		t.Fatalf("Accept calls %v; want one Accept(true)", a)
	}

	select {
	case s := <-f.nodes.syncs:
		t.Fatalf("synced endpoints of %v; a relay-for contract admits no node", s.target)
	case task := <-f.scheduler.tasks:
		t.Fatalf("scheduled %v; a relay-for contract admits no node", task)
	default:
	}
}

// TestReceiveRelayForContractForwardedByMember covers a forwarded relay-for
// contract: a sibling delivers the contract of an app another sibling hosts, and
// it is indexed and saved like one its host pushed.
func TestReceiveRelayForContractForwardedByMember(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())

	forwarder, host := f.addSibling(), f.addSibling()
	signed := relayForContract(astral.GenerateIdentity(), host)

	drop := &recordingDrop{sender: forwarder, object: signed}
	if err := f.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}

	if got := f.auth.received(); len(got) != 1 || got[0] != signed {
		t.Fatalf("indexed %d contracts; want the forwarded relay-for contract", len(got))
	}
	if a := drop.accepted(); len(a) != 1 || !a[0] {
		t.Fatalf("Accept calls %v; want one Accept(true)", a)
	}
}

// TestReceiveAcceptsOnlyOwnExpulsion: a pushed ban that names this node,
// issued by the current user and signed by the user, enters SwarmState and
// makes the node leave the swarm. A ban of another node, a ban from another
// identity, a forged ban and a ban the node gets without a user change
// nothing: a member gets the bans of the others from SwarmState.
func TestReceiveAcceptsOnlyOwnExpulsion(t *testing.T) {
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
// event to a sibling schedules a sibling sync only when this node sent it.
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

		select {
		case task := <-f.scheduler.tasks:
			if _, ok := task.(*SyncNodesTask); !ok {
				t.Fatalf("scheduled %v; want a sibling sync", task)
			}
		default:
			t.Fatal("a local link event to a sibling scheduled no sync")
		}

		if a := drop.accepted(); len(a) != 1 || a[0] {
			t.Fatalf("Accept calls %v; want one Accept(false)", a)
		}
	})
}

// TestReceivePartialLinkCloseSyncsSibling covers the LinkClosedEvent branch: a
// local event that leaves links to a sibling schedules one sync with it; no
// links left, a node outside the swarm, or an event from another node schedule
// nothing.
func TestReceivePartialLinkCloseSyncsSibling(t *testing.T) {
	cases := []struct {
		name      string
		sibling   bool
		linkCount uint8
		local     bool
		sync      bool
	}{
		{"one link left to a sibling", true, 1, true, true},
		{"no link left to a sibling", true, 0, true, false},
		{"one link left to a non-member", false, 1, true, false},
		{"from another node", true, 1, false, false},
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

			if !tc.sync {
				time.Sleep(absenceWindow)
				f.requireNoEffect(t, drop)
				return
			}

			select {
			case task := <-f.scheduler.tasks:
				sync, ok := task.(*SyncNodesTask)
				if !ok || !sync.remoteIdentity.IsEqual(remote) {
					t.Fatalf("scheduled %v; want a sync with the sibling", task)
				}
			case <-time.After(effectTimeout):
				t.Fatal("a partial link close of a sibling scheduled no sync")
			}
			if a := drop.accepted(); len(a) != 1 || a[0] {
				t.Fatalf("Accept calls %v; want one Accept(false)", a)
			}
		})
	}
}

// scheduledSyncs returns the subjects of the SyncNodesTasks scheduled so far and
// drops every other task.
// note: the hook schedules before ReceiveObject returns, so a non-blocking drain sees it.
func (f *receiverFixture) scheduledSyncs() (subjects []*astral.Identity) {
	for {
		select {
		case task := <-f.scheduler.tasks:
			if sync, ok := task.(*SyncNodesTask); ok {
				subjects = append(subjects, sync.remoteIdentity)
			}
		default:
			return
		}
	}
}

// TestReceiveNodeContractSyncsALinkedNewMember: a valid node contract that admits
// a node this node already has a link with schedules one sync with that node,
// as no LinkCreatedEvent sync ran for it. A third node delivers the contract,
// so the sync names the subject, not the sender.
func TestReceiveNodeContractSyncsALinkedNewMember(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)

	relay, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	f.nodes.linked = []*astral.Identity{subject}
	signed := nodeContract(userID, subject)

	drop := &recordingDrop{sender: relay, object: signed}
	if err := f.mod.ReceiveObject(drop); err != nil {
		t.Fatalf("ReceiveObject: %v", err)
	}

	if got := f.auth.received(); len(got) != 1 || got[0] != signed {
		t.Fatalf("indexed %d contracts; want the pushed node contract", len(got))
	}
	if a := drop.accepted(); len(a) != 1 || !a[0] {
		t.Fatalf("Accept calls %v; want one Accept(true)", a)
	}

	syncs := f.scheduledSyncs()
	if len(syncs) != 1 || !syncs[0].IsEqual(subject) {
		t.Fatalf("scheduled syncs with %v; want one sync with the new member %v", syncs, subject)
	}
}

// skippedSync is a pushed node contract that schedules no sync. subject names
// the contract's subject and reports whether it is linked; linkSender links the
// sender; noUser leaves the receiver without a current user.
type skippedSync struct {
	name       string
	noUser     bool
	linkSender bool
	subject    func(f *receiverFixture) (*astral.Identity, bool)
	modify     func(sc *auth.SignedContract)
}

func linkedNewNode(*receiverFixture) (*astral.Identity, bool) { return astral.GenerateIdentity(), true }

var skippedSyncs = []skippedSync{
	{name: "an existing member", subject: func(f *receiverFixture) (*astral.Identity, bool) { return f.addSibling(), true }},
	{name: "a node without a link", subject: func(*receiverFixture) (*astral.Identity, bool) { return astral.GenerateIdentity(), false }},
	{name: "a node without a link from a linked sender", linkSender: true, subject: func(*receiverFixture) (*astral.Identity, bool) {
		return astral.GenerateIdentity(), false
	}},
	{name: "this node", subject: func(f *receiverFixture) (*astral.Identity, bool) { return f.nodeID, true }},
	{name: "an expelled node", subject: func(f *receiverFixture) (*astral.Identity, bool) {
		subject := astral.GenerateIdentity()
		f.seedBan(subject)
		return subject, true
	}},
	{name: "an expired contract", subject: linkedNewNode, modify: func(sc *auth.SignedContract) {
		sc.ExpiresAt = astral.Time(time.Now().Add(-time.Minute))
	}},
	{name: "a receiver without a current user", noUser: true, subject: linkedNewNode},
}

// TestReceiveNodeContractSkipsTheSync: a pushed node contract schedules no sync
// for a node already in the swarm, a node without a link, or this node, and a
// refused contract schedules none for a linked node.
func TestReceiveNodeContractSkipsTheSync(t *testing.T) {
	for _, tc := range skippedSyncs {
		t.Run(tc.name, func(t *testing.T) {
			userID := astral.GenerateIdentity()
			var current *astral.Identity
			if !tc.noUser {
				current = userID
			}
			f := newReceiverFixture(t, current)

			sender := astral.GenerateIdentity()
			subject, linked := tc.subject(f)
			if linked {
				f.nodes.linked = append(f.nodes.linked, subject)
			}
			if tc.linkSender {
				f.nodes.linked = append(f.nodes.linked, sender)
			}

			signed := nodeContract(userID, subject)
			if tc.modify != nil {
				tc.modify(signed)
			}

			drop := &recordingDrop{sender: sender, object: signed}
			if err := f.mod.ReceiveObject(drop); err != nil {
				t.Fatalf("ReceiveObject: %v", err)
			}

			if syncs := f.scheduledSyncs(); len(syncs) != 0 {
				t.Fatalf("scheduled syncs with %v; want none", syncs)
			}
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
