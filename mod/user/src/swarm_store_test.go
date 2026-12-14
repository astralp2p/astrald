package user

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/nearby"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// memFiles is swarmstate.Files in memory.
type memFiles struct {
	mu   sync.Mutex
	data map[string][]byte
}

func newMemFiles() *memFiles { return &memFiles{data: map[string][]byte{}} }

func (f *memFiles) List(*astral.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var names []string
	for name := range f.data {
		names = append(names, name)
	}
	return names, nil
}

func (f *memFiles) Read(_ *astral.Context, name string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.data[name]
	if !ok {
		return nil, os.ErrNotExist
	}
	return data, nil
}

func (f *memFiles) Write(_ *astral.Context, name string, data []byte) (*astral.ObjectID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data[name] = data
	return astral.Resolve(bytes.NewReader(data))
}

func (f *memFiles) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.data)
}

// remove deletes the named file, as a root caller of the VFS can.
func (f *memFiles) remove(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.data, name)
}

// put writes obj as Add writes it, but runs no hook: the state a crash after
// the write leaves.
func (f *memFiles) put(t *testing.T, obj astral.Object) *astral.ObjectID {
	t.Helper()
	data, err := astral.EncodeBytes(obj, astral.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	id := mustID(t, obj)
	if _, err := f.Write(nil, swarmstate.Name(*id, obj), data); err != nil {
		t.Fatal(err)
	}
	return id
}

func mustID(t *testing.T, obj astral.Object) *astral.ObjectID {
	t.Helper()
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// idleNearby broadcasts nothing.
type idleNearby struct {
	nearby.Module
}

func (idleNearby) Broadcast() error { return nil }

// storeFixture is a receiverFixture with a nearby module. A claimed fixture
// holds a membership of its node as the active contract, and the files and the
// ban set hold nothing.
type storeFixture struct {
	*receiverFixture
}

func newStoreFixture(t *testing.T, claimed bool) *storeFixture {
	t.Helper()

	var userID *astral.Identity
	if claimed {
		userID = astral.GenerateIdentity()
	}
	f := &storeFixture{receiverFixture: newReceiverFixture(t, userID)}
	f.mod.Nearby = idleNearby{}
	if claimed {
		if err := f.mod.config.ActiveContract.Set(nil, nodeContract(userID, f.nodeID)); err != nil {
			t.Fatalf("set the active contract: %v", err)
		}
	}
	return f
}

// indexedIDs returns the IDs of the contracts the auth index received.
func (f *storeFixture) indexedIDs(t *testing.T) []string {
	t.Helper()
	var ids []string
	for _, sc := range f.auth.received() {
		ids = append(ids, mustID(t, sc).String())
	}
	return ids
}

// addMember adds a membership of a new node to the store and returns its ID.
func (f *storeFixture) addMember(t *testing.T) *astral.ObjectID {
	t.Helper()
	id, err := f.mod.swarmState.Add(f.mod.ctx, nodeContract(f.userID, astral.GenerateIdentity()))
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	return id
}

// TestSwarmGetReturnsAddedEntry: SwarmGet answers an entry the set holds, and
// nothing for an ID the set lacks or for no ID.
func TestSwarmGetReturnsAddedEntry(t *testing.T) {
	f := newStoreFixture(t, true)
	id := f.addMember(t)

	obj, ok := f.mod.SwarmGet(id)
	if !ok || mustID(t, obj).String() != id.String() {
		t.Fatalf("SwarmGet(%v) = %v, %v; want the added entry", id, obj, ok)
	}
	if _, ok := f.mod.SwarmGet(mustID(t, nodeContract(f.userID, astral.GenerateIdentity()))); ok {
		t.Error("SwarmGet answered an entry the set lacks")
	}
	if _, ok := f.mod.SwarmGet(nil); ok {
		t.Error("SwarmGet answered an entry for no ID")
	}
}

func TestAddedContractIsIndexed(t *testing.T) {
	f := newStoreFixture(t, true)
	sc := nodeContract(f.userID, astral.GenerateIdentity())

	if _, err := f.mod.swarmState.Add(f.mod.ctx, sc); err != nil {
		t.Fatalf("Add: %v", err)
	}

	got := f.indexedIDs(t)
	if want := mustID(t, sc).String(); len(got) != 1 || got[0] != want {
		t.Errorf("auth index received %v, want [%v]", got, want)
	}
}

// TestAddedExpulsionBansSubject checks that an added expulsion enters the ban
// set, and closes the links with its subject.
func TestAddedExpulsionBansSubject(t *testing.T) {
	f := newStoreFixture(t, true)
	subject := f.addSibling()

	if _, err := f.mod.swarmState.Add(f.mod.ctx, sampleSignedValid(f.userID, subject)); err != nil {
		t.Fatalf("Add: %v", err)
	}

	if !f.mod.isBanned(subject) {
		t.Error("the subject is not banned")
	}
	select {
	case id := <-f.nodes.closed:
		if !id.IsEqual(subject) {
			t.Errorf("closed the links with %v, want %v", id, subject)
		}
	default:
		t.Error("the links with the subject stay open")
	}
}

// TestRemovedExpulsionFileKeepsTheBan: a root caller of the VFS removes the
// file of an expulsion; the rescan writes it back, so the ban set built at the
// next ban still bans the subject.
func TestRemovedExpulsionFileKeepsTheBan(t *testing.T) {
	f := newStoreFixture(t, true)
	subject := f.addSibling()
	expulsion := sampleSignedValid(f.userID, subject)
	ban, err := f.mod.swarmState.Add(f.mod.ctx, expulsion)
	if err != nil {
		t.Fatalf("Add the ban: %v", err)
	}
	name := swarmstate.Name(*ban, expulsion)

	f.files.remove(name)
	f.mod.rescanSwarmState()
	if _, err := f.mod.swarmState.Add(f.mod.ctx, sampleSignedValid(f.userID, astral.GenerateIdentity())); err != nil {
		t.Fatalf("Add the next ban: %v", err)
	}

	if !f.mod.isBanned(subject) {
		t.Error("the subject of the removed file is not banned")
	}
	if _, err := f.files.Read(nil, name); err != nil {
		t.Errorf("the file of the ban is not back: %v", err)
	}
}

// TestActiveContractReAddedAtLoad covers a crash after a claim set the active
// contract and before the store held it: the start that follows adds it.
func TestActiveContractReAddedAtLoad(t *testing.T) {
	f := newStoreFixture(t, true)
	active := f.mod.ActiveContract()

	// note: Run loads the store, then passes the first value of Follow, the
	// stored active contract, to onActiveContractChanged.
	f.mod.loadSwarmState()
	f.mod.onActiveContractChanged(active)

	id := mustID(t, active)
	if !f.mod.swarmState.Has(id) {
		t.Error("the store lacks the active contract")
	}
	if _, err := f.files.Read(nil, swarmstate.Name(*id, active)); err != nil {
		t.Errorf("the files lack the active contract: %v", err)
	}
}

// TestUnclaimedNodeStoreInert checks that a node without a user admits no
// entry, from Add or from its files, and applies none.
func TestUnclaimedNodeStoreInert(t *testing.T) {
	f := newStoreFixture(t, false)
	userID := astral.GenerateIdentity()
	f.files.put(t, nodeContract(userID, astral.GenerateIdentity()))

	f.mod.loadSwarmState()
	_, err := f.mod.swarmState.Add(f.mod.ctx, nodeContract(userID, astral.GenerateIdentity()))

	if !errors.Is(err, swarmstate.ErrNotYet) {
		t.Errorf("Add = %v, want %v", err, swarmstate.ErrNotYet)
	}
	if head := f.mod.swarmState.Head(); head != 0 {
		t.Errorf("Head = %v, want 0", head)
	}
	if n := f.files.count(); n != 1 {
		t.Errorf("the files hold %v entries, want the 1 put there", n)
	}
	if got := f.indexedIDs(t); len(got) != 0 {
		t.Errorf("auth index received %v, want none", got)
	}
}

// probeAuth runs probe before each contract it indexes.
type probeAuth struct {
	*indexAuth
	probe func(sc *auth.SignedContract)
}

func (a probeAuth) IndexContract(ctx *astral.Context, sc *auth.SignedContract) error {
	a.probe(sc)
	return a.indexAuth.IndexContract(ctx, sc)
}

// probeNodes runs probe at each CloseLinks call.
type probeNodes struct {
	nodesmod.Module
	probe func(id *astral.Identity)
}

func (n probeNodes) CloseLinks(id *astral.Identity) error {
	n.probe(id)
	return nil
}

func (probeNodes) IsLinked(*astral.Identity) bool { return false }

// TestStoreHookOrderIndexThenEffects checks that the store holds an entry
// before its hook runs, and that the hook bans the subject before it acts on
// the ban.
func TestStoreHookOrderIndexThenEffects(t *testing.T) {
	f := newStoreFixture(t, true)
	subject := f.addSibling()
	sc := nodeContract(f.userID, astral.GenerateIdentity())
	ban := sampleSignedValid(f.userID, subject)

	var storedAtIndex, bannedAtClose []bool
	f.mod.Auth = probeAuth{indexAuth: f.auth, probe: func(*auth.SignedContract) {
		storedAtIndex = append(storedAtIndex, f.mod.swarmState.Has(mustID(t, sc)))
	}}
	f.mod.Nodes = probeNodes{probe: func(*astral.Identity) {
		ok := f.mod.swarmState.Has(mustID(t, ban)) && f.mod.isBanned(subject)
		bannedAtClose = append(bannedAtClose, ok)
	}}

	for _, obj := range []astral.Object{sc, ban} {
		if _, err := f.mod.swarmState.Add(f.mod.ctx, obj); err != nil {
			t.Fatalf("Add %v: %v", obj.ObjectType(), err)
		}
	}

	if len(storedAtIndex) != 1 || !storedAtIndex[0] {
		t.Errorf("store held the contract at IndexContract: %v, want [true]", storedAtIndex)
	}
	if len(bannedAtClose) != 1 || !bannedAtClose[0] {
		t.Errorf("store and set held the ban at CloseLinks: %v, want [true]", bannedAtClose)
	}
}

func TestLoadIndexesStoredContractMissingFromAuthIndex(t *testing.T) {
	f := newStoreFixture(t, true)
	id := f.files.put(t, nodeContract(f.userID, astral.GenerateIdentity()))

	f.mod.loadSwarmState()

	if got := f.indexedIDs(t); len(got) != 1 || got[0] != id.String() {
		t.Errorf("auth index received %v, want [%v]", got, id)
	}
}

func TestLoadAppliesStoredExpulsionOfThisNode(t *testing.T) {
	f := newStoreFixture(t, true)
	f.files.put(t, sampleSignedValid(f.userID, f.nodeID))

	f.mod.loadSwarmState()

	if f.mod.banOf(f.userID, f.nodeID) == nil {
		t.Error("the ban set lacks the ban")
	}
	if ac := f.mod.ActiveContract(); ac != nil {
		t.Error("the node expelled from its swarm keeps its active contract")
	}
}

// settledState is what one settle pass leaves behind.
type settledState struct {
	indexed int
	bans    int
	banned  bool
	active  bool
}

// TestSettlePassIsIdempotent checks that a second settle pass changes nothing,
// and that a stored expulsion of another node leaves its links alone at load.
func TestSettlePassIsIdempotent(t *testing.T) {
	f := newStoreFixture(t, true)
	member := astral.GenerateIdentity()
	f.files.put(t, nodeContract(f.userID, member))
	f.files.put(t, sampleSignedValid(f.userID, member))

	settle := func() settledState {
		f.mod.loadSwarmState()
		return settledState{
			indexed: len(f.auth.received()),
			bans:    len(f.mod.expulsionsBy(f.userID)),
			banned:  f.mod.isBanned(member),
			active:  f.mod.ActiveContract() != nil,
		}
	}

	first := settle()
	second := settle()

	if want := (settledState{indexed: 1, bans: 1, banned: true, active: true}); first != want {
		t.Errorf("first pass left %+v, want %+v", first, want)
	}
	if second != first {
		t.Errorf("second pass left %+v, want %+v", second, first)
	}
	select {
	case id := <-f.nodes.closed:
		t.Errorf("closed the links with %v at load", id)
	default:
	}
}

// why: an entry comes from the network, and the auth and crypto checks read
// the key of each party, so an entry without one is refused before them.
func TestVerifySwarmEntryRefusesMissingPartyAndUnknownKind(t *testing.T) {
	f := newStoreFixture(t, true)
	id := astral.GenerateIdentity()
	noIssuer := nodeContract(nil, id)
	noSubject := nodeContract(id, nil)
	noBody := sampleSignedValid(id, id)
	noBody.Expulsion = nil
	text := astral.String8("not an entry")

	cases := map[string]struct {
		obj  astral.Object
		want error
	}{
		"contract without an issuer":   {noIssuer, errEntryWithoutParty},
		"contract without a subject":   {noSubject, errEntryWithoutParty},
		"signed contract without body": {&auth.SignedContract{IssuerSig: validSig()}, errEntryWithoutParty},
		"expulsion without body":       {noBody, errEntryWithoutParty},
		"object of another kind":       {&text, errUnknownEntryKind},
	}
	for name, c := range cases {
		if err := f.mod.verifySwarmEntry(c.obj); !errors.Is(err, c.want) {
			t.Errorf("%v: verify = %v, want %v", name, err, c.want)
		}
	}
}

// signedEntries returns one entry of each kind SigningOf names, each signed by
// signer with sig.
func signedEntries(signer *astral.Identity, sig *crypto.Signature) []astral.Object {
	return []astral.Object{
		&user.SignedContractRequest{ContractRequest: user.NewContractRequest(signer, signer, nil), FiledBySig: sig},
		&user.SignedExpelRequest{ExpelRequest: user.NewExpelRequest(signer, signer), FiledBySig: sig},
		&user.SignedJoinRequest{JoinRequest: &user.JoinRequest{Carrier: signer}, CarrierSig: sig},
		&user.SignedApproval{Approval: user.NewApproval(signer, nil), IssuerSig: sig},
		&user.SignedDecline{Decline: user.NewDecline(signer, nil), IssuerSig: sig},
		&user.SignedContractProposal{ContractProposal: &user.ContractProposal{ProposedBy: signer}, ProposedBySig: sig},
	}
}

// TestVerifySwarmEntryChecksTheSignatureOfEachKind checks that a request, an
// answer and a proposal pass with the signature crypto accepts, and fail with
// another one or without a signer; a JoinRequest names its carrier as signer.
func TestVerifySwarmEntryChecksTheSignatureOfEachKind(t *testing.T) {
	f := newStoreFixture(t, true)
	signer := astral.GenerateIdentity()

	valid, forged := signedEntries(signer, validSig()), signedEntries(signer, forgedSig())
	for i := range valid {
		if err := f.mod.verifySwarmEntry(valid[i]); err != nil {
			t.Errorf("%v: verify = %v, want nil", valid[i].ObjectType(), err)
		}
		if err := f.mod.verifySwarmEntry(forged[i]); err == nil {
			t.Errorf("%v with a forged signature: verify = nil", forged[i].ObjectType())
		}
	}

	joinedByMember := &user.SignedJoinRequest{JoinRequest: &user.JoinRequest{Joiner: signer}, CarrierSig: validSig()}
	for _, obj := range []astral.Object{&user.SignedContractRequest{}, joinedByMember} {
		if err := f.mod.verifySwarmEntry(obj); !errors.Is(err, errEntryWithoutParty) {
			t.Errorf("%v without a signer: verify = %v, want %v", obj.ObjectType(), err, errEntryWithoutParty)
		}
	}
	if err := f.mod.verifySwarmEntry(&user.ContractSignature{}); err != nil {
		t.Errorf("contract signature: verify = %v, want nil; admission checks it", err)
	}
}

// TestSwarmStateVerifiesContractSignatureWithCrypto checks that the store of
// the module admits a party's signature on a proposal only when crypto accepts
// it.
func TestSwarmStateVerifiesContractSignatureWithCrypto(t *testing.T) {
	f := newStoreFixture(t, true)
	member := astral.GenerateIdentity()
	if _, err := f.mod.swarmState.Add(f.mod.ctx, nodeContract(f.userID, member)); err != nil {
		t.Fatalf("Add the membership: %v", err)
	}
	p := &user.SignedContractProposal{ContractProposal: &user.ContractProposal{
		Contract:   contractWith(member, astral.GenerateIdentity(), "mod.test.action").Contract,
		ProposedBy: member,
	}, ProposedBySig: validSig()}
	if _, err := f.mod.swarmState.Add(f.mod.ctx, p); err != nil {
		t.Fatalf("Add the proposal: %v", err)
	}
	signature := func(sig *crypto.Signature) *user.ContractSignature {
		return &user.ContractSignature{ProposalID: mustID(t, p), Signer: member, Sig: sig}
	}

	if _, err := f.mod.swarmState.Add(f.mod.ctx, signature(forgedSig())); !errors.Is(err, swarmstate.ErrRejected) {
		t.Errorf("Add a forged signature: %v, want %v", err, swarmstate.ErrRejected)
	}
	if _, err := f.mod.swarmState.Add(f.mod.ctx, signature(validSig())); err != nil {
		t.Errorf("Add a valid signature: %v", err)
	}
}

// TestBansDerivedFromStoreAfterRestart: a node that restarts on the files of
// its earlier run, and on nothing else, bans the subjects of the expulsions in
// them once it loads SwarmState: the subject is banned, listed and no member.
func TestBansDerivedFromStoreAfterRestart(t *testing.T) {
	first := newStoreFixture(t, true)
	subject := first.addSibling()
	if _, err := first.mod.swarmState.Add(first.mod.ctx, sampleSignedValid(first.userID, subject)); err != nil {
		t.Fatalf("Add the ban: %v", err)
	}

	restarted := newReceiverFixture(t, first.userID)
	restarted.mod.Nearby = idleNearby{}
	restarted.auth.seed(nodeContract(first.userID, subject))
	restarted.mod.swarmState = restarted.mod.newSwarmState(first.files)
	if err := restarted.mod.config.ActiveContract.Set(nil, first.mod.ActiveContract()); err != nil {
		t.Fatalf("set the active contract: %v", err)
	}
	restarted.mod.loadSwarmState()

	if !restarted.mod.isBanned(subject) {
		t.Error("the restarted node does not ban the subject")
	}
	if bans := restarted.mod.expulsionsBy(first.userID); len(bans) != 1 || !bans[0].Subject.IsEqual(subject) {
		t.Errorf("the restarted node lists the bans %v; want the ban of %v", bans, subject)
	}
	if restarted.mod.IsSwarmMember(subject) {
		t.Error("the restarted node counts the expelled subject a member")
	}
}

// TestExpelledMemberEntriesStayInSetAndAreIgnored: the entries of an expelled
// member stay in SwarmState, a request it files after its ban included, since
// admission reads no expulsion; the readers ignore them: its membership makes
// it no member and its management contract gives it no power.
func TestExpelledMemberEntriesStayInSetAndAreIgnored(t *testing.T) {
	f := newStoreFixture(t, true)
	member := astral.GenerateIdentity()
	request := &user.SignedExpelRequest{
		ExpelRequest: user.NewExpelRequest(member, astral.GenerateIdentity()),
		FiledBySig:   validSig(),
	}
	membership, power := nodeContract(f.userID, member), contractWith(f.userID, member, manageSwarmAction)
	// why: admission refuses a management contract that outlasts every
	// Membership of its subject.
	power.ExpiresAt = membership.ExpiresAt
	entries := []astral.Object{membership, power, sampleSignedValid(f.userID, member), request}
	for _, e := range entries {
		if _, err := f.mod.swarmState.Add(f.mod.ctx, e); err != nil {
			t.Fatalf("Add %v: %v", e.ObjectType(), err)
		}
	}

	for _, e := range entries {
		if !f.mod.swarmState.Has(mustID(t, e)) {
			t.Errorf("the swarm state lacks the %v", e.ObjectType())
		}
	}
	if !f.mod.isBanned(member) {
		t.Error("the member is not banned")
	}
	if f.mod.IsSwarmMember(member) {
		t.Error("the expelled member counts as a member")
	}
	if f.mod.Holds(member, manageSwarmAction) {
		t.Error("the expelled member holds ManageSwarmAction")
	}
}

// admittingAuth runs admit before it indexes a contract, as the auth module
// runs its admitters.
type admittingAuth struct {
	*indexAuth
	admit func(sc *auth.SignedContract) error
}

func (a admittingAuth) IndexContract(ctx *astral.Context, sc *auth.SignedContract) error {
	if err := a.admit(sc); err != nil {
		return err
	}
	return a.indexAuth.IndexContract(ctx, sc)
}

// TestLoadIndexesRelayContractsWithTheBansKnown: the load builds the ban set
// before it indexes the stored contracts, so the rule of the auth index
// (admitToIndex) admits the app contract of a member's host and refuses the one
// of an expelled host.
func TestLoadIndexesRelayContractsWithTheBansKnown(t *testing.T) {
	f := newIndexFixture(t, true)
	f.mod.Auth = admittingAuth{indexAuth: f.auth, admit: f.mod.admitToIndex}
	host, expelled := astral.GenerateIdentity(), astral.GenerateIdentity()
	hosted, banned := hostedAppContract(host, astral.GenerateIdentity()), hostedAppContract(expelled, astral.GenerateIdentity())
	for _, e := range []astral.Object{nodeContract(f.userID, host), nodeContract(f.userID, expelled),
		hosted, banned, sampleSignedValid(f.userID, expelled)} {
		f.files.put(t, e)
	}
	f.mod.bans.Store(nil)

	f.mod.loadSwarmState()

	indexed := f.indexedIDs(t)
	if !slices.Contains(indexed, mustID(t, hosted).String()) {
		t.Error("the load did not index the app contract of a member's host")
	}
	if slices.Contains(indexed, mustID(t, banned).String()) {
		t.Error("the load indexed the app contract of an expelled host")
	}
}

// TestExpulsionAddedBeforeTheLoadLeavesTheBansUnknown: an expulsion added
// before Run loads SwarmState does not build the ban set from the entries
// added so far, which would pass the bans still on disk; the load builds the
// set with both bans.
func TestExpulsionAddedBeforeTheLoadLeavesTheBansUnknown(t *testing.T) {
	f := newStoreFixture(t, true)
	stored, added, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	f.files.put(t, sampleSignedValid(f.userID, stored))
	f.mod.bans.Store(nil)

	if _, err := f.mod.swarmState.Add(f.mod.ctx, sampleSignedValid(f.userID, added)); err != nil {
		t.Fatalf("Add the ban: %v", err)
	}
	if f.mod.bans.Load() != nil {
		t.Fatal("an expulsion added before the load built the ban set")
	}

	f.mod.loadSwarmState()
	if !f.mod.isBanned(stored) || !f.mod.isBanned(added) {
		t.Error("after the load: want the stored and the added ban")
	}
	if f.mod.isBanned(other) {
		t.Error("after the load: want an unbanned identity not banned")
	}
}

// TestRestartedExpelledNodeHoldsNoBan: an expelled node holds its own ban
// until it restarts. The restart finds the active contract cleared, its
// SwarmState admits nothing without a user, and its ban set is empty, so the
// node no longer refuses a membership from the user itself.
func TestRestartedExpelledNodeHoldsNoBan(t *testing.T) {
	first := newStoreFixture(t, true)
	first.files.put(t, sampleSignedValid(first.userID, first.nodeID))
	first.mod.loadSwarmState()
	if first.mod.ActiveContract() != nil {
		t.Fatal("the expelled node keeps its active contract")
	}
	if !first.mod.isExpelled(first.userID, first.nodeID) {
		t.Fatal("before the restart: want the node's own ban held")
	}

	restarted := newReceiverFixture(t, nil)
	restarted.mod.Nearby = idleNearby{}
	restarted.mod.node = &identityNode{id: first.nodeID}
	restarted.mod.swarmState = restarted.mod.newSwarmState(first.files)
	restarted.mod.bans.Store(nil)
	restarted.mod.loadSwarmState()

	if restarted.mod.ActiveContract() != nil {
		t.Error("after the restart: want the active contract still cleared")
	}
	if restarted.mod.isExpelled(first.userID, first.nodeID) {
		t.Error("after the restart: want no ban held on the node itself")
	}
}

// errListFailed is the error of a listing of Files that fails.
var errListFailed = errors.New("the vfs is not mounted")

// listFailingFiles fails List as many times as fails holds, then lists the
// files, as a VFS that is not up yet at start does.
type listFailingFiles struct {
	*memFiles
	fails atomic.Int32
}

func (f *listFailingFiles) List(ctx *astral.Context) ([]string, error) {
	if f.fails.Add(-1) >= 0 {
		return nil, errListFailed
	}
	return f.memFiles.List(ctx)
}

// TestFailedLoadIsRetriedBeforeReady: a load whose listing fails is retried
// after swarmRetryFirst, and the set is applied only once a load succeeds.
// Before the retry the bans are unknown, so every peer reads as banned, a
// stored subject included, and a follow sends nothing; after it the stored
// ban holds alone and the follow lists the set.
func TestFailedLoadIsRetriedBeforeReady(t *testing.T) {
	f := newStoreFixture(t, true)
	f.mod.Auth = &grantingIndexAuth{indexAuth: f.auth}
	// note: ready, so the follow's wait is the store's own.
	f.mod.ready = make(chan struct{})
	close(f.mod.ready)
	clock := newStepClock()
	f.mod.after = clock.after
	files := &listFailingFiles{memFiles: f.files}
	files.fails.Store(1)
	f.mod.swarmState = f.mod.newSwarmState(files)
	f.mod.bans.Store(nil)
	banned, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	stored := f.files.put(t, sampleSignedValid(f.userID, banned))

	loaded := make(chan struct{})
	go func() {
		defer close(loaded)
		f.mod.loadSwarmState()
	}()
	if d := clock.wait(t); d != swarmRetryFirst {
		t.Fatalf("waited %v before the retry; want %v", d, swarmRetryFirst)
	}

	rig := startFollow(t, f.mod, false)
	select {
	case obj := <-rig.objs:
		t.Fatalf("before the retry the follow sent %v; want nothing", obj.ObjectType())
	case <-loaded:
		t.Fatal("the load returned before the retry")
	case <-time.After(absenceWindow):
	}
	if !f.mod.isBanned(banned) || !f.mod.isBanned(other) {
		t.Error("before the retry: want every peer banned, as the bans are unknown")
	}

	clock.step(t)
	requireDone(t, loaded)
	if !f.mod.isBanned(banned) {
		t.Error("after the retry: want the stored ban held")
	}
	if f.mod.isBanned(other) {
		t.Error("after the retry: want an unbanned peer not banned")
	}
	if got := rig.nextID(t); !got.IsEqual(stored) {
		t.Fatalf("after the retry the follow sent %v; want %v", got, stored)
	}
	rig.nextEOS(t)
}
