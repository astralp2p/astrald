package user

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/bip137sig"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	bip137src "github.com/astralp2p/astrald/mod/bip137sig/src"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// bootstrapWords are the words of tests/e2e/import-user-software-key.
const bootstrapWords = "horse soldier imitate stool square buyer verb party enjoy " +
	"result jazz rabbit trigger file benefit cloth term change"

// bootstrapUser is the identity bootstrapWords derive along m/1791'/0'/0'/0/0.
//
// note: computed outside astrald by a pure-Python BIP-39 and BIP-32
// derivation, which reproduces the BIP-39 "TREZOR" vector, BIP-32 test
// vector 1, and the m/44' identity tests/e2e/import-user-software-key pins.
const bootstrapUser = "02564ba75b0fc5869e12c0c89e56a9c4fbec9d23ed01e6d240aac80532fcb10af1"

// claimAuth is the auth module user.bootstrap reaches: the node signs as
// subject with nodeKey, a contract verifies by its two signatures, and the
// contract index is in memory. While fail is set, every subject signature
// after the first failAfter fails with it.
type claimAuth struct {
	*indexAuth
	nodeKey *crypto.PrivateKey

	fail      error
	failAfter int
	signs     int
}

func (a *claimAuth) SignSubject(_ *astral.Context, sc *auth.SignedContract) (*crypto.Signature, error) {
	if a.signs++; a.fail != nil && a.signs > a.failAfter {
		return nil, a.fail
	}
	sig, err := secp256k1sig.SignASN1(a.nodeKey, sc.SignableHash())
	sc.SubjectSig = sig
	return sig, err
}

func (a *claimAuth) VerifyContract(sc *auth.SignedContract) error {
	err := secp256k1sig.VerifyASN1(secp256k1.FromIdentity(sc.Issuer), sc.SignableHash(), sc.IssuerSig)
	if err != nil {
		return err
	}
	return secp256k1sig.VerifyASN1(secp256k1.FromIdentity(sc.Subject), sc.SignableHash(), sc.SubjectSig)
}

var errStoreFailed = errors.New("store failed")

// memObjects keeps every stored object and fails the store of objects of type
// failType.
type memObjects struct {
	objectsmod.Module

	mu       sync.Mutex
	failType string
	stored   []astral.Object
}

func (o *memObjects) WriteDefault() objectsmod.Repository { return nil }

func (o *memObjects) Store(_ *astral.Context, _ objectsmod.Repository, obj astral.Object) (*astral.ObjectID, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if obj.ObjectType() == o.failType {
		return nil, errStoreFailed
	}
	o.stored = append(o.stored, obj)
	return astral.ResolveObjectID(obj)
}

func (o *memObjects) objects() []astral.Object {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]astral.Object(nil), o.stored...)
}

// keyIndex keeps every object handed to AddToIndex.
type keyIndex struct {
	cryptomod.Module

	mu      sync.Mutex
	indexed []astral.Object
}

func (c *keyIndex) AddToIndex(obj astral.Object) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.indexed = append(c.indexed, obj)
	return nil
}

func (c *keyIndex) objects() []astral.Object {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]astral.Object(nil), c.indexed...)
}

// tokenIssuer issues access tokens, records each one it issued, and fails
// every issue while fail is set.
type tokenIssuer struct {
	apphostmod.Module

	mu     sync.Mutex
	fail   error
	issued []*apphost.AccessToken
	ttl    []astral.Duration

	// manager and state answer Manager and NodeState.
	manager *astral.Identity
	state   string
}

func (a *tokenIssuer) CreateAccessToken(id *astral.Identity, ttl astral.Duration) (*apphost.AccessToken, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fail != nil {
		return nil, a.fail
	}
	token := &apphost.AccessToken{Identity: id, Token: astral.String8(astral.GenerateIdentity().String()[:16])}
	a.issued = append(a.issued, token)
	a.ttl = append(a.ttl, ttl)
	return token, nil
}

func (a *tokenIssuer) Manager() *astral.Identity { return a.manager }

func (a *tokenIssuer) NodeState(*astral.Context) string { return a.state }

func (a *tokenIssuer) tokens() []*apphost.AccessToken {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]*apphost.AccessToken(nil), a.issued...)
}

type bootstrapFixture struct {
	mod     *Module
	nodeID  *astral.Identity
	auth    *claimAuth
	objects *memObjects
	keys    *keyIndex
	apphost *tokenIssuer
}

// newBootstrapFixture is an unclaimed node with the real bip137sig derivation.
func newBootstrapFixture() *bootstrapFixture {
	nodeKey := secp256k1.New()
	f := &bootstrapFixture{
		nodeID:  secp256k1.Identity(secp256k1.PublicKey(nodeKey)),
		auth:    &claimAuth{indexAuth: &indexAuth{}, nodeKey: nodeKey},
		objects: &memObjects{},
		keys:    &keyIndex{},
		apphost: &tokenIssuer{},
	}
	f.mod = &Module{
		Deps:         Deps{Apphost: f.apphost, Sys: f.apphost, Auth: f.auth, Objects: f.objects, Crypto: f.keys},
		OptionalDeps: OptionalDeps{Bip137sig: &bip137src.Module{}},
		node:         &identityNode{id: f.nodeID},
		log:          log.New(nil),
		now:          time.Now,
	}
	f.mod.db = memDB()
	f.mod.swarmState = f.mod.newSwarmState(newMemFiles())
	f.mod.refreshBans()
	return f
}

// identityOf derives the user identity of words along UserKeyPath.
func identityOf(t *testing.T, words string) *astral.Identity {
	t.Helper()
	seed, err := bip137sig.MnemonicToSeed(strings.Fields(words), "")
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	key, err := (&bip137src.Module{}).DeriveKey(seed, "m/1791'/0'/0'/0/0")
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	return secp256k1.Identity(secp256k1.PublicKey(&key))
}

// routeBootstrap sends one user.bootstrap query with origin, writes input to
// the op when it is set, and answers what the op wrote once it returned. A
// rejected query answers the rejection.
func routeBootstrap(t *testing.T, f *bootstrapFixture, caller *astral.Identity, origin, queryString string, input astral.Object) ([]astral.Object, error) {
	t.Helper()
	return routeOp(t, f.mod.OpBootstrap, query.New(caller, f.nodeID, queryString, nil), origin, input)
}

// routeOp sends q to the op fn with origin, writes input to the op when it is
// set, and answers what the op wrote once it returned. A rejected query
// answers the rejection.
func routeOp(t *testing.T, fn any, aq *astral.Query, origin string, input astral.Object) ([]astral.Object, error) {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	reports := make(chan *routing.Report, 1)
	op.LogFunc = func(r *routing.Report) { reports <- r }

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	q := astral.Launch(aq)
	if origin != "" {
		q.Extra.Set("origin", origin)
	}

	w := &answerWriter{}
	requester, err := op.RouteQuery(ctx, q, w)
	if err != nil {
		return nil, err
	}
	if input != nil {
		if err := channel.NewSender(requester).Send(input); err != nil {
			t.Fatalf("send input: %v", err)
		}
	}
	requester.Close()

	select {
	case <-reports:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never returned")
	}
	return w.objects(t), nil
}

// startedOp is an op that startOp runs: out keeps what it writes, returned
// receives its return value, and cancel ends its context.
type startedOp struct {
	out      *answerWriter
	returned chan error
	cancel   func()
}

// startOp calls op with q from origin in its own goroutine, on a context that
// cancel ends, and returns at once. The op reads no input.
//
// why no router: routing.Op detaches the op's context from the caller's, and a
// test that ends a wait by cancelling must reach the op's own context.
func startOp(t *testing.T, aq *astral.Query, origin string, op func(*astral.Context, *routing.IncomingQuery) error) *startedOp {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithCancel()
	t.Cleanup(cancel)

	s := &startedOp{out: &answerWriter{}, returned: make(chan error, 1), cancel: cancel}
	q := routing.NewIncomingQuery(aq, s.out, origin)
	go func() { s.returned <- op(ctx, q) }()
	return s
}

// requireWaiting fails unless the op is still running after d.
func (s *startedOp) requireWaiting(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case err := <-s.returned:
		t.Fatalf("the op returned %v after it answered %v; want it waiting", err, s.out.objects(t))
	case <-time.After(d):
	}
}

// answered waits up to d for the op to return, and returns what it wrote and
// its return value.
func (s *startedOp) answered(t *testing.T, d time.Duration) ([]astral.Object, error) {
	t.Helper()
	select {
	case err := <-s.returned:
		return s.out.objects(t), err
	case <-time.After(d):
		t.Fatalf("the op did not return within %v", d)
		return nil, nil
	}
}

// answerWriter is the caller's end of the connection; it keeps every byte the
// op wrote.
type answerWriter struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (w *answerWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *answerWriter) Close() error { return nil }

func (w *answerWriter) objects(t *testing.T) []astral.Object {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()

	var objs []astral.Object
	recv := channel.NewReceiver(bytes.NewReader(w.buf.Bytes()))
	for {
		obj, err := recv.Receive()
		if errors.Is(err, io.EOF) {
			return objs
		}
		if err != nil {
			t.Fatalf("decode answer: %v", err)
		}
		objs = append(objs, obj)
	}
}

// onlyResult fails unless the op answered exactly one BootstrapResult.
func onlyResult(t *testing.T, objs []astral.Object) *user.BootstrapResult {
	t.Helper()
	if len(objs) != 1 {
		t.Fatalf("the op answered %d objects (%v); want one result", len(objs), objs)
	}
	result, ok := objs[0].(*user.BootstrapResult)
	if !ok {
		t.Fatalf("the op answered %v; want a mod.user.bootstrap_result", objs[0])
	}
	return result
}

// checkClaimed fails unless the node holds the claim of userID
// (checkClaimContract), and the node stored and indexed the user's key.
func checkClaimed(t *testing.T, f *bootstrapFixture, userID *astral.Identity) {
	t.Helper()

	checkClaimContract(t, f, userID)
	if !holdsKeyOf(f.keys.objects(), userID) {
		t.Fatal("the user's private key is not indexed")
	}
	if !holdsKeyOf(f.objects.objects(), userID) {
		t.Fatal("the user's private key is not stored")
	}
}

// checkClaimContract fails unless the node stored the claim of userID, three
// contracts from userID to the node, signed by both and expiring at once: a
// Membership, which is the active contract, then a ManageSwarmAction and a
// ManageUserDataAction contract; and SwarmState holds each.
func checkClaimContract(t *testing.T, f *bootstrapFixture, userID *astral.Identity) {
	t.Helper()

	ac := f.mod.ActiveContract()
	if ac == nil {
		t.Fatal("the node is unclaimed")
	}
	claim := storedContracts(f)
	if len(claim) != 1+len(user.ManagementActions) {
		t.Fatalf("the node stored %d contracts; want the three of the claim", len(claim))
	}
	if !user.IsMembership(claim[0].Contract) || !mustID(t, claim[0]).IsEqual(mustID(t, ac)) {
		t.Fatalf("the claim starts with %v; want the active contract, a Membership", claim[0].Permits)
	}
	for i, action := range user.ManagementActions {
		if got, ok := user.ManagementOf(claim[i+1].Contract); !ok || got != action {
			t.Fatalf("contract %d of the claim carries %v; want %v alone", i+1, claim[i+1].Permits, action)
		}
	}
	for _, sc := range claim {
		switch {
		case !sc.Issuer.IsEqual(userID) || !sc.Subject.IsEqual(f.nodeID):
			t.Fatalf("claim contract %v -> %v; want %v -> %v", sc.Issuer, sc.Subject, userID, f.nodeID)
		case !sc.ExpiresAt.Time().Equal(ac.ExpiresAt.Time()):
			t.Fatalf("claim contract expires at %v; want %v, the expiry of the Membership", sc.ExpiresAt, ac.ExpiresAt)
		case !f.mod.swarmState.Has(mustID(t, sc)):
			t.Fatalf("SwarmState lacks the claim contract of %v", sc.Permits[0].Action)
		}
		if err := f.auth.VerifyContract(sc); err != nil {
			t.Fatalf("claim contract signatures: %v", err)
		}
	}
}

// storedContracts returns the contracts f stored, in the order stored.
func storedContracts(f *bootstrapFixture) (found []*auth.SignedContract) {
	for _, obj := range f.objects.objects() {
		if sc, ok := obj.(*auth.SignedContract); ok {
			found = append(found, sc)
		}
	}
	return found
}

func holdsKeyOf(objs []astral.Object, userID *astral.Identity) bool {
	for _, obj := range objs {
		key, ok := obj.(*crypto.PrivateKey)
		if ok && secp256k1.Identity(secp256k1.PublicKey(key)).IsEqual(userID) {
			return true
		}
	}
	return false
}

// checkUnchanged fails unless the node is unclaimed and stored nothing.
func checkUnchanged(t *testing.T, f *bootstrapFixture) {
	t.Helper()
	if f.mod.ActiveContract() != nil {
		t.Fatal("the node is claimed")
	}
	if n := len(f.objects.objects()); n != 0 {
		t.Fatalf("the node stored %d objects; want none", n)
	}
	if n := len(f.keys.objects()); n != 0 {
		t.Fatalf("the node indexed %d keys; want none", n)
	}
}

// checkNoWords fails if any stored object is a string16, the type the words
// travel as.
func checkNoWords(t *testing.T, f *bootstrapFixture) {
	t.Helper()
	for _, obj := range f.objects.objects() {
		if _, ok := obj.(*astral.String16); ok {
			t.Fatalf("the node stored a string16: %v", obj)
		}
	}
}

// TestBootstrapClaimsWithGivenWords: the words claim the node for the user
// they derive along m/1791'/0'/0'/0/0, and the reply carries no words.
func TestBootstrapClaimsWithGivenWords(t *testing.T) {
	f := newBootstrapFixture()

	objs, err := routeBootstrap(t, f, f.nodeID, "", "user.bootstrap", astral.NewString16(bootstrapWords))
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	result := onlyResult(t, objs)

	if result.Identity.String() != bootstrapUser {
		t.Fatalf("identity %v; want %v", result.Identity, bootstrapUser)
	}
	if result.Mnemonic != "" {
		t.Fatal("the reply carries the words the caller sent")
	}
	checkClaimed(t, f, result.Identity)
	checkNoWords(t, f)
	checkUserToken(t, f, result)
}

// checkUserToken fails unless the node issued exactly one access token, for the
// claimed user with the default lifetime, and the reply carries it.
func checkUserToken(t *testing.T, f *bootstrapFixture, result *user.BootstrapResult) {
	t.Helper()
	tokens := f.apphost.tokens()
	if len(tokens) != 1 {
		t.Fatalf("the node issued %d access tokens; want one", len(tokens))
	}
	if !tokens[0].Identity.IsEqual(result.Identity) {
		t.Fatalf("token issued for %v; want the user %v", tokens[0].Identity, result.Identity)
	}
	if f.apphost.ttl[0] != apphostmod.DefaultTokenDuration {
		t.Fatalf("token lifetime %v; want %v", f.apphost.ttl[0], apphostmod.DefaultTokenDuration)
	}
	if result.Token == "" || result.Token != tokens[0].Token {
		t.Fatalf("reply token %q; want the issued token %q", result.Token, tokens[0].Token)
	}
}

// TestBootstrapGeneratesWords: -generate claims the node and returns 24 words
// that derive the user it claimed for.
func TestBootstrapGeneratesWords(t *testing.T) {
	f := newBootstrapFixture()

	objs, err := routeBootstrap(t, f, f.nodeID, astral.OriginLocal, "user.bootstrap?generate=true", nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	result := onlyResult(t, objs)

	words := strings.Fields(string(result.Mnemonic))
	if len(words) != 24 {
		t.Fatalf("the reply carries %d words; want 24", len(words))
	}
	if !identityOf(t, string(result.Mnemonic)).IsEqual(result.Identity) {
		t.Fatal("the returned words do not derive the returned identity")
	}
	checkClaimed(t, f, result.Identity)
	checkNoWords(t, f)
	checkUserToken(t, f, result)
}

// TestBootstrapTokenFailureLeavesTheNodeClaimed: a token the node cannot issue
// is answered with its error, after the claim.
func TestBootstrapTokenFailureLeavesTheNodeClaimed(t *testing.T) {
	f := newBootstrapFixture()
	f.apphost.fail = errors.New("token store failed")

	objs, err := routeBootstrap(t, f, f.nodeID, "", "user.bootstrap", astral.NewString16(bootstrapWords))
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if len(objs) != 1 || objs[0].ObjectType() != "error_message" {
		t.Fatalf("the op answered %v; want one error_message", objs)
	}
	if got := objs[0].(astral.Error).Error(); got != "token store failed" {
		t.Fatalf("error %q; want the token failure", got)
	}
	checkClaimed(t, f, identityOf(t, bootstrapWords))
}

// TestBootstrapRejects: every refused query is answered with a single
// error_message, and leaves the node as it was.
func TestBootstrapRejects(t *testing.T) {
	cases := []struct {
		name   string
		origin string
		caller func(f *bootstrapFixture) *astral.Identity
		answer astral.Error
	}{
		{"network origin", astral.OriginNetwork, func(f *bootstrapFixture) *astral.Identity { return f.nodeID }, astral.NewErrOriginNotAllowed(astral.OriginNetwork)},
		{"mcp origin", astral.OriginMCP, func(f *bootstrapFixture) *astral.Identity { return f.nodeID }, astral.NewErrOriginNotAllowed(astral.OriginMCP)},
		{"caller other than the node", "", func(*bootstrapFixture) *astral.Identity { return astral.GenerateIdentity() }, auth.ErrNotPermitted},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newBootstrapFixture()

			objs, err := routeBootstrap(t, f, c.caller(f), c.origin, "user.bootstrap?generate=true", nil)
			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if len(objs) != 1 || objs[0].ObjectType() != "error_message" || objs[0].(astral.Error).Error() != c.answer.Error() {
				t.Fatalf("the op answered %v; want %q", objs, c.answer)
			}
			if n := len(f.objects.objects()); n != 0 {
				t.Fatalf("the node stored %d objects; want none", n)
			}
			if n := len(f.apphost.tokens()); n != 0 {
				t.Fatalf("the node issued %d access tokens; want none", n)
			}
			if f.mod.ActiveContract() != nil {
				t.Fatal("the node is claimed")
			}
		})
	}
}

// TestBootstrapRefusesAClaimedNode: a claimed node answers user.ErrAlreadyClaimed
// and keeps its contract, with nothing stored and no token issued.
func TestBootstrapRefusesAClaimedNode(t *testing.T) {
	f := newBootstrapFixture()
	owner := astral.GenerateIdentity()
	err := f.mod.config.ActiveContract.Set(nil, &auth.SignedContract{Contract: &auth.Contract{Issuer: owner}})
	if err != nil {
		t.Fatalf("seed active contract: %v", err)
	}

	objs, err := routeBootstrap(t, f, f.nodeID, "", "user.bootstrap?generate=true", nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if len(objs) != 1 || objs[0].ObjectType() != "error_message" {
		t.Fatalf("the op answered %v; want one error_message", objs)
	}
	if got, want := objs[0].(astral.Error).Error(), user.ErrAlreadyClaimed.Error(); got != want {
		t.Fatalf("error %q; want %q", got, want)
	}
	if n := len(f.objects.objects()); n != 0 {
		t.Fatalf("the node stored %d objects; want none", n)
	}
	if !f.mod.ActiveContract().Issuer.IsEqual(owner) {
		t.Fatal("the active contract changed")
	}
	if n := len(f.apphost.tokens()); n != 0 {
		t.Fatalf("the node issued %d access tokens; want none", n)
	}
}

// TestBootstrapRefusesWithoutChange: a refusal after the query is accepted
// answers its error and leaves the node unclaimed with nothing stored.
func TestBootstrapRefusesWithoutChange(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(f *bootstrapFixture)
		words   string
		want    string
	}{
		{"invalid checksum", func(*bootstrapFixture) {}, strings.Repeat("horse ", 18), bip137sig.ErrInvalidMnemonic.Error()},
		{"wrong word count", func(*bootstrapFixture) {}, "horse soldier", bip137sig.ErrInvalidMnemonicWordCount.Error()},
		{"no bip137sig module", func(f *bootstrapFixture) { f.mod.Bip137sig = nil }, bootstrapWords, errNoKeyDeriver.Error()},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newBootstrapFixture()
			c.prepare(f)

			objs, err := routeBootstrap(t, f, f.nodeID, "", "user.bootstrap", astral.NewString16(c.words))
			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if len(objs) != 1 || objs[0].ObjectType() != "error_message" {
				t.Fatalf("the op answered %v; want one error_message", objs)
			}
			if got := objs[0].(astral.Error).Error(); got != c.want {
				t.Fatalf("error %q; want %q", got, c.want)
			}
			checkUnchanged(t, f)
		})
	}
}

// TestBootstrapRetryCompletesClaim: a claim that fails after the user's key
// is stored leaves the node unclaimed, and the same words complete it.
func TestBootstrapRetryCompletesClaim(t *testing.T) {
	f := newBootstrapFixture()
	f.objects.failType = auth.SignedContract{}.ObjectType()

	words := strings.Fields(bootstrapWords)
	_, err := f.mod.bootstrap(nil, words, "")
	if !errors.Is(err, errStoreFailed) {
		t.Fatalf("first call: %v; want the injected store failure", err)
	}
	if f.mod.ActiveContract() != nil {
		t.Fatal("the node is claimed after a failed contract store")
	}

	f.objects.failType = ""
	userID, err := f.mod.bootstrap(nil, words, "")
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	checkClaimed(t, f, userID)
}

// TestClaimRefusesSecondClaim: a claim on a claimed node answers errClaimed
// and leaves the active contract as it was.
func TestClaimRefusesSecondClaim(t *testing.T) {
	f := newBootstrapFixture()
	owner := astral.GenerateIdentity()
	err := f.mod.config.ActiveContract.Set(nil, &auth.SignedContract{Contract: &auth.Contract{Issuer: owner}})
	if err != nil {
		t.Fatalf("seed active contract: %v", err)
	}

	err = f.mod.claim(nil, nil, nodeContract(astral.GenerateIdentity(), f.nodeID))
	if !errors.Is(err, errClaimed) {
		t.Fatalf("claim: %v; want errClaimed", err)
	}
	if !f.mod.ActiveContract().Issuer.IsEqual(owner) {
		t.Fatal("the active contract changed")
	}
	if n := len(f.objects.objects()); n != 0 {
		t.Fatalf("the node stored %d objects; want none", n)
	}
}

// TestConcurrentClaimsCommitOnce: of claims that race for one node, exactly
// one commits and becomes the active contract and its only stored object; every
// other is refused with errClaimed.
func TestConcurrentClaimsCommitOnce(t *testing.T) {
	const n = 8

	f := newBootstrapFixture()
	claims := make([]*auth.SignedContract, n)
	for i := range claims {
		userKey := secp256k1.New()
		userID := secp256k1.Identity(secp256k1.PublicKey(userKey))
		sc := &auth.SignedContract{Contract: membershipContract(t, userID, f.nodeID, 24*time.Hour)}
		var err error
		if sc.IssuerSig, err = secp256k1sig.SignASN1(userKey, sc.SignableHash()); err != nil {
			t.Fatalf("issuer sig: %v", err)
		}
		if _, err = f.auth.SignSubject(nil, sc); err != nil {
			t.Fatalf("subject sig: %v", err)
		}
		claims[i] = sc
	}

	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = f.mod.claim(nil, nil, claims[i])
		}()
	}
	wg.Wait()

	winner := -1
	for i, err := range errs {
		switch {
		case err == nil && winner < 0:
			winner = i
		case err == nil:
			t.Fatalf("claims %d and %d both committed", winner, i)
		case !errors.Is(err, errClaimed):
			t.Fatalf("claim %d: %v; want errClaimed", i, err)
		}
	}
	if winner < 0 {
		t.Fatal("no claim committed")
	}
	if ac := f.mod.ActiveContract(); ac == nil || !ac.Issuer.IsEqual(claims[winner].Issuer) {
		t.Fatalf("the active contract is %v; want the claim of %v", ac, claims[winner].Issuer)
	}
	if got := len(f.objects.objects()); got != 1 {
		t.Fatalf("%d objects stored; want the winner's claim alone", got)
	}
}

// TestBootstrapAdmitsTheManager: the appointed manager claims the node with
// its App identity and receives the User token.
func TestBootstrapAdmitsTheManager(t *testing.T) {
	f := newBootstrapFixture()
	manager := astral.GenerateIdentity()
	f.apphost.manager = manager

	objs, err := routeBootstrap(t, f, manager, "", "user.bootstrap", astral.NewString16(bootstrapWords))
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	result := onlyResult(t, objs)
	checkClaimed(t, f, result.Identity)
	if result.Token == "" {
		t.Fatal("the manager received no User token")
	}
}

// TestBootstrapStillClaimsUnclaimedNode: user.bootstrap is the claim path that
// survives the deletion of the contract-based claim ops and of the claim
// exception of auth.sign_contract. The node's own session claims an unclaimed
// node, the claim contract lands in SwarmState, and a second call with other
// words leaves the first user in place.
func TestBootstrapStillClaimsUnclaimedNode(t *testing.T) {
	f := newBootstrapFixture()

	objs, err := routeBootstrap(t, f, f.nodeID, "", "user.bootstrap", astral.NewString16(bootstrapWords))
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	result := onlyResult(t, objs)
	checkClaimed(t, f, result.Identity)
	if !f.mod.swarmState.Has(mustID(t, f.mod.ActiveContract())) {
		t.Fatal("the claim contract is not in SwarmState")
	}

	objs, err = routeBootstrap(t, f, f.nodeID, "", "user.bootstrap?generate=true", nil)
	if err != nil {
		t.Fatalf("second route: %v", err)
	}
	requireRefusal(t, objs, user.ErrAlreadyClaimed.Error())
	checkClaimed(t, f, result.Identity)
}

// TestBootstrapRefusesAnAppThatIsNotTheManager: another App identity is not
// permitted, with or without a manager appointed.
func TestBootstrapRefusesAnAppThatIsNotTheManager(t *testing.T) {
	for name, manager := range map[string]*astral.Identity{"no manager": nil, "another manager": astral.GenerateIdentity()} {
		f := newBootstrapFixture()
		f.apphost.manager = manager

		// note: the op refuses before it reads the words, so none are sent.
		objs, err := routeBootstrap(t, f, astral.GenerateIdentity(), "", "user.bootstrap?generate=true", nil)
		if err != nil {
			t.Fatalf("%v: route: %v", name, err)
		}
		if len(objs) != 1 || objs[0].(*astral.ErrorMessage).Error() != auth.ErrNotPermitted.Error() {
			t.Fatalf("%v: answered %v; want %v", name, objs, auth.ErrNotPermitted)
		}
		checkUnchanged(t, f)
	}
}

// keySigner is the crypto module of key mode: it signs as the one key it
// holds, records every object it signs, and while fail is set fails every
// signature after the first failAfter.
type keySigner struct {
	*keyIndex
	key *crypto.PrivateKey

	mu        sync.Mutex
	fail      error
	failAfter int
	signed    []crypto.SignableTextObject
}

func (c *keySigner) Sign(_ *astral.Context, key *crypto.PublicKey, obj crypto.SignableTextObject) (*crypto.Signature, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail != nil && len(c.signed) >= c.failAfter {
		return nil, c.fail
	}
	if !secp256k1.Identity(key).IsEqual(secp256k1.Identity(secp256k1.PublicKey(c.key))) {
		return nil, errors.New("no signer holds the key")
	}
	c.signed = append(c.signed, obj)
	return secp256k1sig.SignASN1(c.key, obj.SignableHash())
}

func (c *keySigner) objects() []crypto.SignableTextObject {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]crypto.SignableTextObject(nil), c.signed...)
}

// newKeyModeFixture is an unclaimed node without the bip137sig module whose
// crypto module signs as a user key no word derives, and that user.
func newKeyModeFixture() (*bootstrapFixture, *keySigner, *astral.Identity) {
	f := newBootstrapFixture()
	f.mod.Bip137sig = nil
	signer := &keySigner{keyIndex: f.keys, key: secp256k1.New()}
	f.mod.Crypto = signer
	return f, signer, secp256k1.Identity(secp256k1.PublicKey(signer.key))
}

// otherKeySigner is keySigner that signs with its own key whatever key it is
// asked to sign with.
type otherKeySigner struct{ *keySigner }

func (c otherKeySigner) Sign(_ *astral.Context, _ *crypto.PublicKey, obj crypto.SignableTextObject) (*crypto.Signature, error) {
	return secp256k1sig.SignASN1(c.key, obj.SignableHash())
}

// TestBootstrapKeyModeRefusesASignatureByAnotherKey: user.bootstrap in key
// mode answers an error when the crypto module signs the claim with a key
// other than the user's. The node stays unclaimed, SwarmState holds no entry,
// and no token is issued.
func TestBootstrapKeyModeRefusesASignatureByAnotherKey(t *testing.T) {
	f, signer, _ := newKeyModeFixture()
	f.mod.Crypto = otherKeySigner{signer}
	userID := secp256k1.Identity(secp256k1.PublicKey(secp256k1.New()))

	objs, err := routeBootstrap(t, f, f.nodeID, "", "user.bootstrap?key="+userID.String(), nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	// why the verify error: the claim's issuer signature is checked against
	// the user's key before the node claims (validateActiveContract).
	requireRefusal(t, objs, "verify: invalid signature")
	checkUnchanged(t, f)
	if head := f.mod.swarmState.Head(); head != 0 {
		t.Fatalf("SwarmState holds %d entries; want none", head)
	}
	if n := len(f.apphost.tokens()); n != 0 {
		t.Fatalf("the node issued %d access tokens; want none", n)
	}
}

// TestBootstrapKeyModeSignsThroughCrypto: user.bootstrap with a key claims the
// node for that user with the three claim contracts that the crypto module
// signs as the user, one signature each, as a Coldcard asks three presses. It
// reads no words and needs no bip137sig module. The node stores no key and no
// words, adds the claim to SwarmState and answers a token of the user and no
// words.
func TestBootstrapKeyModeSignsThroughCrypto(t *testing.T) {
	f, signer, userID := newKeyModeFixture()

	objs, err := routeBootstrap(t, f, f.nodeID, "", "user.bootstrap?key="+userID.String(), nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	result := onlyResult(t, objs)
	if !result.Identity.IsEqual(userID) || result.Mnemonic != "" {
		t.Fatalf("reply %v with words %q; want the user %v and no words", result.Identity, result.Mnemonic, userID)
	}
	checkClaimContract(t, f, userID)
	checkUserToken(t, f, result)

	claim, signed := storedContracts(f), signer.objects()
	if len(signed) != len(claim) {
		t.Fatalf("the crypto module signed %d objects; want the %d claim contracts", len(signed), len(claim))
	}
	for i, sc := range claim {
		if !bytes.Equal(signed[i].SignableHash(), sc.SignableHash()) {
			t.Fatalf("signature %d of the crypto module is not on claim contract %d", i, i)
		}
	}
	if n := len(f.keys.objects()); n != 0 {
		t.Fatalf("the node indexed %d keys; want none", n)
	}
	if stored := f.objects.objects(); len(stored) != len(claim) {
		t.Fatalf("the node stored %v; want the claim contracts alone", stored)
	}
}

// TestClaimSignsThreeContracts: signClaim builds the claim of the node for
// the user, a Membership, a ManageSwarmAction and a ManageUserDataAction
// contract in that order, answering no request and expiring together after
// DefaultContractValidity, and signs each once as the user and as the node.
func TestClaimSignsThreeContracts(t *testing.T) {
	f := newBootstrapFixture()
	userKey := secp256k1.New()
	userID := secp256k1.Identity(secp256k1.PublicKey(userKey))
	var asked []*auth.Contract

	start := time.Now()
	claim, err := f.mod.signClaim(nil, userID, func(c *auth.Contract) (*crypto.Signature, error) {
		asked = append(asked, c)
		return secp256k1sig.SignASN1(userKey, c.SignableHash())
	})
	if err != nil {
		t.Fatalf("signClaim: %v", err)
	}

	if len(claim) != 3 || len(asked) != 3 {
		t.Fatalf("signed %d contracts with %d user signatures; want three of each", len(claim), len(asked))
	}
	actions := append([]string{user.MemberAction{}.ObjectType()}, user.ManagementActions...)
	for i, sc := range claim {
		switch {
		case sc.Contract != asked[i]:
			t.Fatalf("contract %d is not the one signed as the user", i)
		case len(sc.Permits) != 1 || string(sc.Permits[0].Action) != actions[i]:
			t.Fatalf("contract %d carries %v; want %v alone", i, sc.Permits, actions[i])
		case !sc.Issuer.IsEqual(userID) || !sc.Subject.IsEqual(f.nodeID) || sc.RequestID != nil:
			t.Fatalf("contract %d is %v -> %v for %v; want %v -> %v for no request", i, sc.Issuer, sc.Subject, sc.RequestID, userID, f.nodeID)
		case !sc.ExpiresAt.Time().Equal(claim[0].ExpiresAt.Time()):
			t.Fatalf("contract %d expires at %v; want %v", i, sc.ExpiresAt, claim[0].ExpiresAt)
		}
		if err := f.auth.VerifyContract(sc); err != nil {
			t.Fatalf("contract %d signatures: %v", i, err)
		}
	}
	if expires := claim[0].ExpiresAt.Time(); expires.Before(start.Add(usermod.DefaultContractValidity)) ||
		expires.After(time.Now().Add(usermod.DefaultContractValidity)) {
		t.Fatalf("the claim expires at %v; want DefaultContractValidity from now", expires)
	}
}

// TestRestoreFromWordsGetsThree: two nodes that each claim with the same words
// each hold the three claim contracts of the one user the words derive.
func TestRestoreFromWordsGetsThree(t *testing.T) {
	for _, name := range []string{"the first node", "a node restored from the words"} {
		f := newBootstrapFixture()
		userID, err := f.mod.bootstrap(nil, strings.Fields(bootstrapWords), "")
		if err != nil {
			t.Fatalf("%s: bootstrap: %v", name, err)
		}
		if userID.String() != bootstrapUser {
			t.Fatalf("%s: claimed for %v; want %v", name, userID, bootstrapUser)
		}
		checkClaimed(t, f, userID)
	}
}

// TestClaimStoresNothingWhenASignatureFails: a signature of the second claim
// contract that fails, as the user or as the node, fails user.bootstrap; the
// node stays unclaimed, stores no contract, no key and no words, SwarmState
// holds no entry, and no token is issued.
func TestClaimStoresNothingWhenASignatureFails(t *testing.T) {
	declined := errors.New("declined on the device")
	for _, c := range []struct {
		name  string
		setup func(f *bootstrapFixture, signer *keySigner) (query string, input astral.Object)
	}{
		{"the user key declines", func(f *bootstrapFixture, signer *keySigner) (string, astral.Object) {
			signer.fail, signer.failAfter = declined, 1
			return "user.bootstrap?key=" + secp256k1.Identity(secp256k1.PublicKey(signer.key)).String(), nil
		}},
		{"the node fails to sign", func(f *bootstrapFixture, _ *keySigner) (string, astral.Object) {
			f.mod.Bip137sig, f.mod.Crypto = &bip137src.Module{}, f.keys
			f.auth.fail, f.auth.failAfter = declined, 1
			return "user.bootstrap", astral.NewString16(bootstrapWords)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, signer, _ := newKeyModeFixture()
			q, input := c.setup(f, signer)

			objs, err := routeBootstrap(t, f, f.nodeID, "", q, input)
			if err != nil {
				t.Fatalf("route: %v", err)
			}
			requireRefusal(t, objs, declined.Error())
			checkUnchanged(t, f)
			if head := f.mod.swarmState.Head(); head != 0 {
				t.Fatalf("SwarmState holds %d entries; want none", head)
			}
			if n := len(f.apphost.tokens()); n != 0 {
				t.Fatalf("the node issued %d access tokens; want none", n)
			}
		})
	}
}

// TestBootstrapKeyModeRefusesWithoutChange: a key with generate or a
// passphrase, and a signature the crypto module refuses, answer an error and
// leave the node unclaimed with nothing stored and no token issued.
func TestBootstrapKeyModeRefusesWithoutChange(t *testing.T) {
	declined := errors.New("declined on the device")
	cases := []struct {
		name    string
		prepare func(signer *keySigner)
		args    string
		want    string
	}{
		{"key and generate", func(*keySigner) {}, "&generate=true", errKeyWithWords.Error()},
		{"key and passphrase", func(*keySigner) {}, "&passphrase=extra", errKeyWithWords.Error()},
		{"signer declines", func(s *keySigner) { s.fail = declined }, "", declined.Error()},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, signer, userID := newKeyModeFixture()
			c.prepare(signer)

			objs, err := routeBootstrap(t, f, f.nodeID, "", "user.bootstrap?key="+userID.String()+c.args, nil)
			if err != nil {
				t.Fatalf("route: %v", err)
			}
			requireRefusal(t, objs, c.want)
			checkUnchanged(t, f)
			if n := len(f.apphost.tokens()); n != 0 {
				t.Fatalf("the node issued %d access tokens; want none", n)
			}
		})
	}

	t.Run("key no signer holds", func(t *testing.T) {
		f, _, _ := newKeyModeFixture()
		objs, err := routeBootstrap(t, f, f.nodeID, "", "user.bootstrap?key="+astral.GenerateIdentity().String(), nil)
		if err != nil {
			t.Fatalf("route: %v", err)
		}
		requireRefusal(t, objs, "no signer holds the key")
		checkUnchanged(t, f)
	})
}
