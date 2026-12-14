package messaging

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// stubObjects stores every object in nowhere and says it did.
type stubObjects struct {
	objectsmod.Module
	stored []astral.Object
}

func (s *stubObjects) WriteDefault() objectsmod.Repository { return nil }

func (s *stubObjects) Store(_ *astral.Context, _ objectsmod.Repository, obj astral.Object) (*astral.ObjectID, error) {
	s.stored = append(s.stored, obj)
	return &astral.ObjectID{}, nil
}

// CreateAccessToken issues a token for the identity and records it, or answers
// createErr when the test set one.
func (s *stubApphost) CreateAccessToken(id *astral.Identity, d astral.Duration) (*apphost.AccessToken, error) {
	if s.createErr != nil {
		return nil, s.createErr
	}

	token := astral.GenerateIdentity().String()
	s.tokens[token] = id
	return &apphost.AccessToken{
		Identity:  id,
		Token:     astral.String8(token),
		ExpiresAt: astral.Time(time.Now().Add(time.Duration(d))),
	}, nil
}

// A participant create_mailbox mints has a mailbox the moment it is answered:
// the node hosts it under the hosting contract the identity signed, a delivery
// to it lands and it reads the message, with nothing else on the node knowing
// it exists.
func TestACreatedIdentityReceivesMail(t *testing.T) {
	mod, apphost, dir := testIdentityModule(t)

	cred, err := mod.CreateMailbox(mod.ctx, "scout", 0)
	if err != nil {
		t.Fatalf("create identity: %v", err)
	}

	if !mod.hosts(cred.Identity) {
		t.Fatal("the node does not host the created identity's mailbox")
	}
	if !dir.aliases["scout"].IsEqual(cred.Identity) || cred.Alias != "scout" {
		t.Fatalf("alias %q not bound to the created identity", cred.Alias)
	}
	if !apphost.tokens[string(cred.Token)].IsEqual(cred.Identity) {
		t.Fatal("the answered token is not one apphost issued for the identity")
	}

	obj := deliverOverRouter(t, mod, cred.Identity, &messaging.Message{ID: testID(1), Content: "welcome"})
	if _, ok := obj.(*astral.Ack); !ok {
		t.Fatalf("delivery answered %T, want an ack", obj)
	}

	res, err := mod.ReadMessages(context.Background(), cred.Identity, &messaging.ReadMessagesRequest{
		Refs: []*messaging.MessageRef{{Box: messaging.BoxInbox, ID: testID(1)}},
	})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(res.Messages) != 1 || res.Messages[0].Content == nil || *res.Messages[0].Content != "welcome" {
		t.Fatalf("the created participant read %+v", res)
	}
}

// create_mailbox provisions two separate contracts: the hosted_app contract
// from this node to the new identity, and a hosting contract from the new
// identity to this node carrying one non-delegable host_mailbox_action permit
// that expires after the module's hostingDuration. Both are signed, indexed and
// stored, and the index row names the hosting one.
func TestCreateMailboxProvisionsASeparateHostingContract(t *testing.T) {
	mod, _, _ := testIdentityModule(t)
	mod.hostingDuration = 48 * time.Hour
	before := time.Now()

	cred, err := mod.CreateMailbox(mod.ctx, "", 0)
	if err != nil {
		t.Fatalf("create identity: %v", err)
	}

	hosting := hostingContracts(t, mod, cred.Identity)
	if len(hosting) != 1 {
		t.Fatalf("%v hosting contracts indexed, want 1", len(hosting))
	}
	if !hosting[0].Issuer.IsEqual(cred.Identity) {
		t.Fatalf("the hosting contract is issued by %v, want the new identity %v", hosting[0].Issuer, cred.Identity)
	}
	checkHostingContract(t, mod, hosting[0], before)

	hosted, err := authorityOf(mod).SignedContracts().
		WithSubject(cred.Identity).
		WithAction(&apphost.HostedAppAction{}).
		Find(mod.ctx)
	if err != nil || len(hosted) != 1 {
		t.Fatalf("hosted_app contracts: %v, err %v; want 1", len(hosted), err)
	}
	if len(hosted[0].HasPermit(messaging.HostMailboxAction{}.ObjectType())) != 0 {
		t.Fatal("the hosted_app contract carries the hosting permit; the two must be separate")
	}

	row, err := mod.db.FindMailbox(cred.Identity)
	if err != nil {
		t.Fatalf("index row: %v", err)
	}
	hostingID, _ := astral.ResolveObjectID(hosting[0])
	if row.ContractID == nil || !row.ContractID.IsEqual(hostingID) {
		t.Fatalf("the index row names %v, want the hosting contract %v", row.ContractID, hostingID)
	}

	if n := len(mod.Objects.(*stubObjects).stored); n != 3 {
		t.Fatalf("%v objects stored, want the key and both contracts", n)
	}
}

// TestParticipantGetsHostedAppContract: create_mailbox indexes the hosted_app
// contract this node issues the new participant, of the hosted_app shape,
// valid for ContractDuration and signed by both parties, and pushes it to no
// sibling: it calls nothing on the objects module but Store and WriteDefault.
// A sibling learns the contract through the swarm state (child 10).
func TestParticipantGetsHostedAppContract(t *testing.T) {
	mod, _, _ := testIdentityModule(t)
	defer func() {
		// note: stubObjects embeds a nil module, so a push panics.
		if r := recover(); r != nil {
			t.Fatalf("create_mailbox pushed: %v", r)
		}
	}()

	cred, err := mod.CreateMailbox(mod.ctx, "", 0)
	if err != nil {
		t.Fatalf("create mailbox: %v", err)
	}

	hosted, err := authorityOf(mod).SignedContracts().
		WithIssuer(mod.node.Identity()).
		WithSubject(cred.Identity).
		WithAction(&apphost.HostedAppAction{}).
		Find(mod.ctx)
	if err != nil || len(hosted) != 1 {
		t.Fatalf("hosted_app contracts of this node to the participant: %v, err %v; want 1", len(hosted), err)
	}
	if !apphostmod.IsHostedAppContract(hosted[0].Contract) {
		t.Fatalf("the contract permits %v; want one hosted_app permit", hosted[0].Permits)
	}
	if hosted[0].IssuerSig == nil || hosted[0].SubjectSig == nil {
		t.Fatal("the indexed hosted_app contract lacks a signature; a sibling admits a contract both parties signed")
	}
	want := time.Now().Add(ContractDuration)
	if got := hosted[0].ExpiresAt.Time(); got.Before(want.Add(-time.Hour)) || got.After(want) {
		t.Fatalf("the contract expires at %v; want about %v", got, want)
	}
}

// checkHostingContract asserts the hosting contract's shape: subject this node,
// one permit for host_mailbox_action with no constraint and no delegation,
// expiring the module's hostingDuration after before.
func checkHostingContract(t *testing.T, mod *Module, sc *auth.SignedContract, before time.Time) {
	t.Helper()

	if !sc.Subject.IsEqual(mod.node.Identity()) {
		t.Fatalf("the contract's subject is %v, want this node %v", sc.Subject, mod.node.Identity())
	}
	if len(sc.Permits) != 1 {
		t.Fatalf("%v permits, want exactly the hosting one", len(sc.Permits))
	}
	p := sc.Permits[0]
	if string(p.Action) != (messaging.HostMailboxAction{}).ObjectType() || p.Delegation != 0 || p.Constraints != nil {
		t.Fatalf("permit %v delegation %v constraints %v, want host_mailbox_action, 0, none", p.Action, p.Delegation, p.Constraints)
	}

	expires := sc.ExpiresAt.Time()
	low, high := before.Add(mod.hostingDuration), time.Now().Add(mod.hostingDuration)
	if expires.Before(low.Add(-time.Second)) || expires.After(high.Add(time.Second)) {
		t.Fatalf("the contract expires at %v, want within %v..%v", expires, low, high)
	}
}

// A create that fails after the hosting contract is signed leaves no mailbox
// this node serves: the index row is written last, and the signed contract
// alone serves nothing.
func TestAFailedCreateLeavesNoServedMailbox(t *testing.T) {
	mod, apphost, _ := testIdentityModule(t)
	apphost.createErr = errors.New("token store is down")

	if _, err := mod.CreateMailbox(mod.ctx, "", 0); err == nil {
		t.Fatal("the create answered no error when the token could not be issued")
	}

	rows, err := mod.db.ListMailboxes()
	if err != nil || len(rows) != 0 {
		t.Fatalf("index rows after a failed create: %v, err %v; want none", len(rows), err)
	}
	if n := mod.mailboxes.Len(); n != 0 {
		t.Fatalf("%v mailboxes mirrored after a failed create, want none", n)
	}
}

// relayIndexWatch is the test's auth module, watching the hosted_app contract
// create_mailbox indexes: whether the new identity's key was already stored
// or indexed at that moment, and refusing the contract when err is set.
type relayIndexWatch struct {
	authmod.Module
	objects *stubObjects
	keys    *keyring

	err     error
	indexed bool // a hosted_app contract reached the index
	keyHeld bool // its subject's key was stored or indexed when it did
}

func (w *relayIndexWatch) IndexContract(ctx *astral.Context, sc *auth.SignedContract) error {
	if len(sc.HasPermit(apphost.HostedAppAction{}.ObjectType())) == 0 {
		return w.Module.IndexContract(ctx, sc)
	}

	_, indexedKey := w.keys.find(secp256k1.FromIdentity(sc.Subject))
	w.keyHeld = indexedKey || storedKey(w.objects)

	if w.err != nil {
		return w.err
	}
	w.indexed = true
	return w.Module.IndexContract(ctx, sc)
}

// storedKey reports whether any private key reached the store.
func storedKey(objects *stubObjects) bool {
	for _, obj := range objects.stored {
		if _, ok := obj.(*crypto.PrivateKey); ok {
			return true
		}
	}
	return false
}

// watchRelayIndex puts a relayIndexWatch in front of the module's auth.
func watchRelayIndex(mod *Module, err error) *relayIndexWatch {
	w := &relayIndexWatch{
		Module:  mod.Auth,
		objects: mod.Objects.(*stubObjects),
		keys:    keysOf(mod),
		err:     err,
	}
	mod.Auth = w
	return w
}

// The key create_mailbox mints enters the store and the crypto index only
// once the node's hosted_app contract to it is indexed.
func TestCreateMailboxIndexesTheHostedAppContractBeforeTheKey(t *testing.T) {
	mod, _, _ := testIdentityModule(t)
	keys := keysOf(mod)
	watch := watchRelayIndex(mod, nil)

	cred, err := mod.CreateMailbox(mod.ctx, "", 0)
	if err != nil {
		t.Fatalf("create identity: %v", err)
	}

	if !watch.indexed {
		t.Fatal("create_mailbox indexed no hosted_app contract")
	}
	if watch.keyHeld {
		t.Fatal("the key was stored or indexed before its hosted_app contract was indexed")
	}
	if _, ok := keys.find(secp256k1.FromIdentity(cred.Identity)); !ok {
		t.Fatal("the created identity's key is not indexed")
	}
}

// A failure injected between minting the key and indexing its hosted_app
// contract leaves no key: none is stored, none is indexed, and no mailbox is
// served.
func TestAFailedHostedAppContractLeavesNoKey(t *testing.T) {
	mod, _, _ := testIdentityModule(t)
	keys := keysOf(mod)
	before := len(keys.keys)
	watchRelayIndex(mod, errors.New("index refused"))

	if _, err := mod.CreateMailbox(mod.ctx, "", 0); err == nil {
		t.Fatal("the create answered no error when the hosted_app contract could not be indexed")
	}

	if n := len(keys.keys); n != before {
		t.Fatalf("%v keys indexed after a failed hosted_app contract, want %v", n, before)
	}
	if storedKey(mod.Objects.(*stubObjects)) {
		t.Fatal("a key was stored after a failed hosted_app contract")
	}

	rows, err := mod.db.ListMailboxes()
	if err != nil || len(rows) != 0 {
		t.Fatalf("index rows after a failed create: %v, err %v; want none", len(rows), err)
	}
}
