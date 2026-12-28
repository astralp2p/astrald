package apphost

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/mod/objects"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// testNonce is a registration nonce of minNonceLength characters.
const testNonce = "k7m2q5x9r3v4n8p1w6c0h2j5t9"

// The steps apphost.register takes that decide whether a registration can be
// visible before its key is held: the key entering the store and the crypto
// index, and the hosting contract entering the auth index, which makes it the
// result of its request.
const (
	stepIndexRelay = "index hosting contract"
	stepStoreKey   = "store key"
	stepIndexKey   = "index key"
	stepStoreRelay = "store hosting contract"
)

// registerSteps records, in order, the steps apphost.register takes. It
// refuses to index a hosting contract when indexErr is set, and to store a key
// when keyErr is set.
type registerSteps struct {
	mu       sync.Mutex
	steps    []string
	indexErr error
	keyErr   error
}

func (r *registerSteps) record(step string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steps = append(r.steps, step)
}

func (r *registerSteps) taken() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.steps)
}

// registerAuth signs every contract without checking it, and records the
// hosting contract it indexes.
type registerAuth struct {
	hostingSigner
	steps *registerSteps
}

func (a registerAuth) IndexContract(_ *astral.Context, sc *auth.SignedContract) error {
	if len(sc.HasClause(apphostapi.HostedIdentityRole{}.ObjectType())) == 0 {
		return nil
	}
	if a.steps.indexErr != nil {
		return a.steps.indexErr
	}
	a.steps.record(stepIndexRelay)
	return nil
}

// registerKeys records every key handed to the crypto index.
type registerKeys struct {
	hostingKeys
	steps *registerSteps
}

func (k registerKeys) AddToIndex(obj astral.Object) error {
	if _, ok := obj.(*cryptoapi.PrivateKey); ok {
		k.steps.record(stepIndexKey)
	}
	return nil
}

// registerStore records every key it stores and keeps nothing. It refuses
// a key while steps.keyErr is set.
type registerStore struct {
	hostingStore
	steps *registerSteps
}

func (s registerStore) Store(_ *astral.Context, _ objects.Repository, obj astral.Object) (*astral.ObjectID, error) {
	if _, ok := obj.(*cryptoapi.PrivateKey); ok {
		if err := s.steps.failKey(); err != nil {
			return nil, err
		}
		s.steps.record(stepStoreKey)
	}
	return &astral.ObjectID{}, nil
}

// failKey returns keyErr.
func (r *registerSteps) failKey() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.keyErr
}

// registerWith answers a module that completes apphost.register and records
// its steps in steps.
func registerWith(t *testing.T, steps *registerSteps) *Module {
	t.Helper()

	mod := hostingRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}

	w := newRecordingWriter()
	if err := register(t, mod, &apphostapi.RegisterRequest{}, w); err != nil {
		t.Fatalf("apphost.register refused: %v", err)
	}
	awaitClose(t, w)

	return mod
}

// TestRegisterStoresTheKeyBeforeTheHostedAppContract: the key apphost.register
// mints enters the store and the crypto index before its hosting contract
// is indexed, which makes the contract the result of its request.
func TestRegisterStoresTheKeyBeforeTheHostedAppContract(t *testing.T) {
	steps := &registerSteps{}
	registerWith(t, steps)

	want := []string{stepStoreKey, stepIndexKey, stepIndexRelay}
	if got := steps.taken(); !slices.Equal(got, want) {
		t.Fatalf("apphost.register took steps %q; want %q", got, want)
	}
}

// addingUser is a claimed user module that records what is added to SwarmState.
// note: the embedded nil interface panics on any other method.
type addingUser struct {
	usermod.Module
	added []astral.Object
}

func (u *addingUser) Identity() *astral.Identity { return astral.GenerateIdentity() }

func (u *addingUser) SwarmAdd(_ *astral.Context, obj astral.Object) (*astral.ObjectID, error) {
	u.added = append(u.added, obj)
	return astral.ResolveObjectID(obj)
}

// TestRegisterSharesTheContractThroughSwarmStateOnly: the provisioning of
// apphost.register indexes the new app's hosting contract, adds it to
// SwarmState and issues the token. It calls nothing else on the user module,
// and nothing but Store and WriteDefault on the objects module. A sibling
// learns the contract through SwarmState.
// why ProvisionApp and not the op: the op recovers a panic.
func TestRegisterSharesTheContractThroughSwarmStateOnly(t *testing.T) {
	steps := &registerSteps{}
	mod := hostingRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}
	u := &addingUser{}
	mod.User = u
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("apphost.register called the user module or pushed: %v", r)
		}
	}()

	token, err := mod.ProvisionApp(astral.NewContext(nil), nil)
	if err != nil || token == nil {
		t.Fatalf("provisioning answered token %v, error %v; want a token", token, err)
	}
	if !slices.Contains(steps.taken(), stepIndexRelay) {
		t.Fatalf("apphost.register took steps %q; want the hosting contract indexed", steps.taken())
	}
	if len(u.added) != 1 || !u.added[0].(*auth.SignedContract).Subject.IsEqual(token.Identity) {
		t.Fatalf("added %v to SwarmState; want the hosting contract of %v", u.added, token.Identity)
	}
}

// TestRegisterIssuesNoTokenWhenTheHostedAppContractFails injects a failure of the
// index of the hosting contract: the registration indexes no hosting contract and
// issues no token. The key it stored before may stay, unused.
func TestRegisterIssuesNoTokenWhenTheHostedAppContractFails(t *testing.T) {
	steps := &registerSteps{indexErr: errors.New("index refused")}
	mod := registerWith(t, steps)

	if got := steps.taken(); slices.Contains(got, stepIndexRelay) {
		t.Fatalf("a failed hosting contract left steps %q; want no hosting contract indexed", got)
	}

	var tokens []dbAccessToken
	if err := mod.db.Find(&tokens).Error; err != nil {
		t.Fatalf("list tokens: %v", err)
	}
	if len(tokens) != 0 {
		t.Fatalf("a failed registration issued %d tokens; want none", len(tokens))
	}
}

// registrarUser is the SwarmState of a claimed node in which an approver
// approves every registration request at once: SwarmAwait mints the app of a
// request as the MintApp reactor does, once, and returns its contract. While
// expire is set, every request expires with no result instead. SwarmEach lists
// the seeded entries, then the requests filed through SwarmAdd and the results
// SwarmAwait minted, in the order they were added.
//
// note: the embedded nil interface panics on any other method.
type registrarUser struct {
	usermod.Module
	owner  *astral.Identity
	host   *Module
	expire bool
	seeded []astral.Object

	mu      sync.Mutex
	added   []astral.Object
	results map[astral.ObjectID]*auth.SignedContract
}

func newRegistrarUser(host *Module) *registrarUser {
	return &registrarUser{owner: astral.GenerateIdentity(), host: host, results: map[astral.ObjectID]*auth.SignedContract{}}
}

func (u *registrarUser) Identity() *astral.Identity { return u.owner }

func (u *registrarUser) SwarmEach(_ *astral.Context, fn func(*astral.ObjectID, astral.Object) bool) error {
	u.mu.Lock()
	entries := slices.Concat(u.seeded, u.added)
	u.mu.Unlock()
	for _, obj := range entries {
		id, err := astral.ResolveObjectID(obj)
		if err != nil {
			return err
		}
		if !fn(id, obj) {
			return nil
		}
	}
	return nil
}

// SwarmAdd takes a registration request, or the hosting contract a claimed
// node shares (shareAppContract).
func (u *registrarUser) SwarmAdd(_ *astral.Context, obj astral.Object) (*astral.ObjectID, error) {
	switch obj.(type) {
	case *apphostapi.SignedRegisterIdentityRequest, *auth.SignedContract:
	default:
		return nil, astral.NewErrUnexpectedObject(obj)
	}
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		return nil, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.added = append(u.added, obj)
	return id, nil
}

func (u *registrarUser) SwarmAwait(ctx *astral.Context, id *astral.ObjectID, _ func(astral.Object)) (astral.Object, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.expire {
		return nil, usermod.ErrRequestExpired
	}
	if sc, ok := u.results[*id]; ok {
		return sc, nil
	}
	sc, err := u.host.storeAppContract(ctx, secp256k1.New(), id)
	if err != nil {
		return nil, err
	}
	u.results[*id] = sc
	u.added = append(u.added, sc)
	return sc, nil
}

// filed returns the registration requests filed so far, in order.
func (u *registrarUser) filed() (filed []*apphostapi.SignedRegisterIdentityRequest) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, obj := range u.added {
		if r, ok := obj.(*apphostapi.SignedRegisterIdentityRequest); ok {
			filed = append(filed, r)
		}
	}
	return filed
}

// resultOf returns the app's contract that SwarmAwait minted for the request
// with the ID, or nil.
func (u *registrarUser) resultOf(id *astral.ObjectID) *auth.SignedContract {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.results[*id]
}

// registrarOf returns the SwarmState of the registrar mod.
func registrarOf(mod *Module) *registrarUser { return mod.User.(*registrarUser) }

// answerOf waits for the op to close the caller's connection and returns the
// first object it answered.
func answerOf(t *testing.T, w *recordingWriter) astral.Object {
	t.Helper()
	awaitClose(t, w)

	w.mu.Lock()
	defer w.mu.Unlock()
	obj, err := channel.NewReceiver(bytes.NewReader(w.buf.Bytes())).Receive()
	if err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	return obj
}

// registerToken routes apphost.register as queryString with req as its input,
// and returns the access token it answered.
func registerToken(t *testing.T, mod *Module, queryString string, req *apphostapi.RegisterRequest) *apphostapi.AccessToken {
	t.Helper()
	w := newRecordingWriter()
	if err := routeSending(t, mod.OpRegister, astral.GenerateIdentity(), queryString, req, w); err != nil {
		t.Fatalf("route %v: %v", queryString, err)
	}
	answer := answerOf(t, w)
	token, ok := answer.(*apphostapi.AccessToken)
	if !ok {
		t.Fatalf("%v answered %v; want an access token", queryString, answer)
	}
	return token
}

// TestRegisterFilesOneRequestAndReturnsToken: apphost.register files one
// registration request that this node files and signs, answerable for an
// hour, and answers a token of the app its result names.
func TestRegisterFilesOneRequestAndReturnsToken(t *testing.T) {
	mod := hostingRegistrar(t)
	u := registrarOf(mod)

	token := registerToken(t, mod, "apphost.register", &apphostapi.RegisterRequest{})

	filed := u.filed()
	if len(filed) != 1 {
		t.Fatalf("filed %d requests; want 1", len(filed))
	}
	r := filed[0]
	if !r.FiledBy.IsEqual(mod.node.Identity()) || r.FiledBySig == nil || !userapi.ValidRequestTimeout(r.FiledAt, r.Timeout) {
		t.Fatalf("filed a request by %v, signed %v, from %v to %v; want one this node signs, answerable for an hour",
			r.FiledBy, r.FiledBySig != nil, r.FiledAt, r.Timeout)
	}
	if app := u.resultOf(entryID(t, r)).Subject; !token.Identity.IsEqual(app) {
		t.Fatalf("answered a token of %v; want the app %v of the result", token.Identity, app)
	}
}

// TestRepeatedCallWithSameNonceReattaches: a second call that presents the
// nonce of the first re-attaches to the request the first filed, which holds
// the SHA-256 of the nonce, and receives another token of the same app.
func TestRepeatedCallWithSameNonceReattaches(t *testing.T) {
	mod := hostingRegistrar(t)

	first := registerToken(t, mod, "apphost.register?nonce="+testNonce, &apphostapi.RegisterRequest{})
	second := registerToken(t, mod, "apphost.register?nonce="+testNonce, &apphostapi.RegisterRequest{})

	filed := registrarOf(mod).filed()
	if len(filed) != 1 {
		t.Fatalf("two calls with one nonce filed %d requests; want 1", len(filed))
	}
	if want := sha256.Sum256([]byte(testNonce)); !bytes.Equal(filed[0].RegistrantHash, want[:]) {
		t.Fatalf("the request holds the registrant hash %x; want %x", filed[0].RegistrantHash, want)
	}
	if !second.Identity.IsEqual(first.Identity) || second.Token == first.Token {
		t.Fatalf("the calls received tokens of %v and %v; want two tokens of one app", first.Identity, second.Identity)
	}
}

// TestRegisterRefusesAReattachAfterATokenWasDeleted: once a token of the app
// was deleted, the nonce of its request receives no further token, however many
// the app still holds, and files no request. Another nonce registers another app.
func TestRegisterRefusesAReattachAfterATokenWasDeleted(t *testing.T) {
	mod := hostingRegistrar(t)
	first := registerToken(t, mod, "apphost.register?nonce="+testNonce, &apphostapi.RegisterRequest{})
	kept := registerToken(t, mod, "apphost.register?nonce="+testNonce, &apphostapi.RegisterRequest{})

	if err := mod.DeleteAccessToken(string(first.Token)); err != nil {
		t.Fatalf("delete the token: %v", err)
	}
	for range 2 {
		w := newRecordingWriter()
		if err := routeSending(t, mod.OpRegister, astral.GenerateIdentity(), "apphost.register?nonce="+testNonce, &apphostapi.RegisterRequest{}, w); err != nil {
			t.Fatalf("route: %v", err)
		}
		wantDeclined(t, answerOf(t, w), apphostmod.ErrRegistrationDeclined)
	}

	if tokens := issuedTokens(t, mod); len(tokens) != 1 || tokens[0].Token != string(kept.Token) {
		t.Fatalf("the node holds the tokens %v; want only the one not deleted", tokens)
	}
	if n := len(registrarOf(mod).filed()); n != 1 {
		t.Fatalf("one nonce filed %d requests; want 1", n)
	}
	other := registerToken(t, mod, "apphost.register?nonce=p3w8z1c6m5q2r7v4k9n0h3j8s1", &apphostapi.RegisterRequest{})
	if other.Identity.IsEqual(first.Identity) {
		t.Fatalf("another nonce received a token of the app %v whose token was deleted", first.Identity)
	}
}

// TestRegisterAnswersTheFirstTokenOfAnAppMintedWhileItsCallerWasAway: a call
// whose request already has a result, and whose app never got a token,
// receives one and files no second request.
func TestRegisterAnswersTheFirstTokenOfAnAppMintedWhileItsCallerWasAway(t *testing.T) {
	mod := hostingRegistrar(t)
	u := registrarOf(mod)
	ctx := astral.NewContext(nil)
	id, err := mod.registrationRequest(ctx, &apphostapi.RegisterRequest{}, "", registrantHash(testNonce))
	if err != nil {
		t.Fatalf("file the request: %v", err)
	}
	if _, err = u.SwarmAwait(ctx, id, nil); err != nil {
		t.Fatalf("mint the app: %v", err)
	}

	token := registerToken(t, mod, "apphost.register?nonce="+testNonce, &apphostapi.RegisterRequest{})

	if app := u.resultOf(id).Subject; !token.Identity.IsEqual(app) {
		t.Fatalf("answered a token of %v; want the app %v", token.Identity, app)
	}
	if n := len(u.filed()); n != 1 {
		t.Fatalf("the call left %d requests; want 1", n)
	}
}

// TestCallWithOtherNonceFilesOwnRequestAndNeverGetsTheToken: while the
// request of one nonce is open, a call with another nonce files a request of
// its own and receives a token of another app, and the first nonce still
// re-attaches to its own request.
func TestCallWithOtherNonceFilesOwnRequestAndNeverGetsTheToken(t *testing.T) {
	mod := hostingRegistrar(t)

	owner := registerToken(t, mod, "apphost.register?nonce="+testNonce, &apphostapi.RegisterRequest{})
	other := registerToken(t, mod, "apphost.register?nonce=p3w8z1c6m5q2r7v4k9n0h3j8s1", &apphostapi.RegisterRequest{})
	again := registerToken(t, mod, "apphost.register?nonce="+testNonce, &apphostapi.RegisterRequest{})

	if n := len(registrarOf(mod).filed()); n != 2 {
		t.Fatalf("two nonces filed %d requests; want 2", n)
	}
	if other.Identity.IsEqual(owner.Identity) {
		t.Fatalf("a call with another nonce received a token of the app %v of an open request", owner.Identity)
	}
	if !again.Identity.IsEqual(owner.Identity) {
		t.Fatalf("the first nonce re-attached to %v; want its app %v", again.Identity, owner.Identity)
	}
}

// TestRegisterReattachesOnlyToAnOpenRequestOfThisNode: a call files a request
// of its own when the request that holds the hash of its nonce has timed out,
// or was filed by another node, and that request gets no result.
func TestRegisterReattachesOnlyToAnOpenRequestOfThisNode(t *testing.T) {
	for name, seed := range map[string]func(self *astral.Identity) *apphostapi.SignedRegisterIdentityRequest{
		"timed out": func(self *astral.Identity) *apphostapi.SignedRegisterIdentityRequest {
			r := registrationFiledBy(self)
			r.FiledAt = astral.Time(time.Now().Add(-2 * time.Hour))
			r.Timeout = userapi.RequestDeadline(r.FiledAt)
			return r
		},
		"filed by another node": func(*astral.Identity) *apphostapi.SignedRegisterIdentityRequest {
			return registrationFiledBy(astral.GenerateIdentity())
		},
	} {
		t.Run(name, func(t *testing.T) {
			mod := hostingRegistrar(t)
			u := registrarOf(mod)
			seeded := seed(mod.node.Identity())
			hash := sha256.Sum256([]byte(testNonce))
			seeded.RegistrantHash = hash[:]
			u.seeded = []astral.Object{seeded}

			registerToken(t, mod, "apphost.register?nonce="+testNonce, &apphostapi.RegisterRequest{})

			if n := len(u.filed()); n != 1 {
				t.Fatalf("filed %d requests; want a request of its own", n)
			}
			if u.resultOf(entryID(t, seeded)) != nil {
				t.Fatal("the call re-attached to the request that holds the hash of its nonce")
			}
		})
	}
}

// gatedUser is registrarUser whose SwarmEach reports each call on entered and
// lists nothing until release is closed.
type gatedUser struct {
	*registrarUser
	entered chan struct{}
	release chan struct{}
}

func (u *gatedUser) SwarmEach(ctx *astral.Context, fn func(*astral.ObjectID, astral.Object) bool) error {
	u.entered <- struct{}{}
	<-u.release
	return u.registrarUser.SwarmEach(ctx, fn)
}

// TestTwoCallsWithOneNonceFileOneRequest: of two calls with one nonce that
// run at once, the second waits until the first has filed its request and
// re-attaches to it, so both receive a token of one app.
func TestTwoCallsWithOneNonceFileOneRequest(t *testing.T) {
	mod := hostingRegistrar(t)
	u := &gatedUser{registrarUser: registrarOf(mod), entered: make(chan struct{}, 2), release: make(chan struct{})}
	mod.User = u
	entered := func(wait time.Duration) bool {
		select {
		case <-u.entered:
			return true
		case <-time.After(wait):
			return false
		}
	}

	const q = "apphost.register?nonce=" + testNonce
	first, second := newRecordingWriter(), newRecordingWriter()
	if err := routeSending(t, mod.OpRegister, astral.GenerateIdentity(), q, &apphostapi.RegisterRequest{}, first); err != nil {
		t.Fatalf("route the first call: %v", err)
	}
	if !entered(10 * time.Second) {
		t.Fatal("the first call never looked for an open request")
	}
	if err := routeSending(t, mod.OpRegister, astral.GenerateIdentity(), q, &apphostapi.RegisterRequest{}, second); err != nil {
		t.Fatalf("route the second call: %v", err)
	}
	// why the wait: a second call that is not held back looks for an open
	// request while the first has filed none.
	entered(500 * time.Millisecond)
	close(u.release)

	a, okA := answerOf(t, first).(*apphostapi.AccessToken)
	b, okB := answerOf(t, second).(*apphostapi.AccessToken)
	if !okA || !okB {
		t.Fatal("a call answered no access token")
	}
	if n := len(u.filed()); n != 1 {
		t.Fatalf("two calls with one nonce at once filed %d requests; want 1", n)
	}
	if !a.Identity.IsEqual(b.Identity) {
		t.Fatalf("the calls received tokens of %v and %v; want one app", a.Identity, b.Identity)
	}
}

// TestRegisterWithoutNonceNeverReattaches: a call without a nonce, or with an
// empty one, files a request with no registrant hash and receives a token of
// its own app, even when the requests of earlier calls are open.
func TestRegisterWithoutNonceNeverReattaches(t *testing.T) {
	mod := hostingRegistrar(t)

	apps := map[string]bool{}
	for _, q := range []string{"apphost.register", "apphost.register", "apphost.register?nonce="} {
		apps[registerToken(t, mod, q, &apphostapi.RegisterRequest{}).Identity.String()] = true
	}

	filed := registrarOf(mod).filed()
	if len(filed) != 3 || len(apps) != 3 {
		t.Fatalf("three calls without a nonce filed %d requests for %d apps; want 3 and 3", len(filed), len(apps))
	}
	for _, r := range filed {
		if len(r.RegistrantHash) != 0 {
			t.Fatalf("a request filed without a nonce holds the registrant hash %x", r.RegistrantHash)
		}
	}
}

// TestRegisterRefusesAShortNonce: a call whose nonce is one character
// shorter than minNonceLength is refused with errShortNonce, and the set
// holds no request; a call whose nonce is minNonceLength characters long files
// one request.
func TestRegisterRefusesAShortNonce(t *testing.T) {
	mod := hostingRegistrar(t)
	long := testNonce
	if len(long) != minNonceLength {
		t.Fatalf("the test nonce has %d characters; want %d", len(long), minNonceLength)
	}

	short := newRecordingWriter()
	if err := routeSending(t, mod.OpRegister, astral.GenerateIdentity(), "apphost.register?nonce="+long[1:], &apphostapi.RegisterRequest{}, short); err != nil {
		t.Fatalf("route the short nonce: %v", err)
	}
	if got, want := short.refusal(t), errShortNonce.Error(); got != want {
		t.Fatalf("a %d-character nonce answered %q; want %q", len(long)-1, got, want)
	}
	if n := len(registrarOf(mod).filed()); n != 0 {
		t.Fatalf("a short nonce filed %d requests", n)
	}

	registerToken(t, mod, "apphost.register?nonce="+long, &apphostapi.RegisterRequest{})
	if n := len(registrarOf(mod).filed()); n != 1 {
		t.Fatalf("a %d-character nonce filed %d requests; want 1", len(long), n)
	}
}

// TestRegisterFillsNameAndOriginOfTheRequest: the request carries the name the
// app gives itself, and the web origin of the caller.
func TestRegisterFillsNameAndOriginOfTheRequest(t *testing.T) {
	mod := hostingRegistrar(t)

	req := &apphostapi.RegisterRequest{Name: "Player"}
	wantToken(t, registerFrom(t, mod, "https://player.example", req))

	filed := registrarOf(mod).filed()
	if len(filed) != 1 {
		t.Fatalf("filed %d requests; want 1", len(filed))
	}
	r := filed[0]
	if r.Name != "Player" || r.Origin != "https://player.example" {
		t.Fatalf("filed name %q, origin %q; want Player, https://player.example", r.Name, r.Origin)
	}
}

// foreignResultUser is registrarUser whose SwarmAwait returns, for every
// request, the contract from issuer to subject that names it.
type foreignResultUser struct {
	*registrarUser
	issuer, subject *astral.Identity
}

func (u *foreignResultUser) SwarmAwait(_ *astral.Context, id *astral.ObjectID, _ func(astral.Object)) (astral.Object, error) {
	return &auth.SignedContract{Contract: &auth.Contract{Issuer: u.issuer, Subject: u.subject, RequestID: id}}, nil
}

// unheldKeys signs as hostingKeys does and holds no private key.
type unheldKeys struct{ hostingKeys }

func (unheldKeys) PrivateKeyID(*cryptoapi.PublicKey) (*astral.ObjectID, error) {
	return nil, errors.New("key not held")
}

// TestRegisterRefusesAResultWhoseKeyIsNotHeld: apphost.register refuses a
// result that names its request when this node holds no key of its issuer,
// or when its subject is another node, with errForeignResult, and issues no
// token for it.
func TestRegisterRefusesAResultWhoseKeyIsNotHeld(t *testing.T) {
	for name, c := range map[string]struct {
		keys    cryptomod.Module
		foreign bool
	}{
		"a subject whose key is not held": {keys: unheldKeys{}},
		"an issuer other than this node":  {keys: hostingKeys{}, foreign: true},
	} {
		t.Run(name, func(t *testing.T) {
			mod := hostingRegistrar(t)
			mod.Crypto = c.keys
			issuer := mod.node.Identity()
			if c.foreign {
				issuer = astral.GenerateIdentity()
			}
			mod.User = &foreignResultUser{registrarUser: registrarOf(mod), issuer: issuer, subject: astral.GenerateIdentity()}

			answer := registerFrom(t, mod, "", &apphostapi.RegisterRequest{})
			if msg, ok := answer.(*astral.ErrorMessage); !ok || msg.Error() != errForeignResult.Error() {
				t.Fatalf("answered %v; want %q", answer, errForeignResult)
			}
			if tokens := issuedTokens(t, mod); len(tokens) != 0 {
				t.Fatalf("a foreign result was issued %d tokens", len(tokens))
			}
		})
	}
}

// TestRegisterRefusesNetworkOrigin: a caller over a link is refused before
// any request is filed, nonce or not, and no app is minted.
func TestRegisterRefusesNetworkOrigin(t *testing.T) {
	mod := hostingRegistrar(t)
	caller := astral.GenerateIdentity()
	q := astral.Launch(query.New(caller, caller, "apphost.register?nonce="+testNonce, nil))
	q.Extra.Set("origin", astral.OriginNetwork)
	w := newRecordingWriter()

	if err := routeQuerySending(t, mod.OpRegister, q, &apphostapi.RegisterRequest{}, w); err != nil {
		t.Fatalf("route: %v", err)
	}

	if got, want := w.refusal(t), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if n := len(registrarOf(mod).filed()); n != 0 {
		t.Fatalf("a network caller filed %d requests", n)
	}
	if tokens := issuedTokens(t, mod); len(tokens) != 0 {
		t.Fatalf("a network caller was issued %d tokens", len(tokens))
	}
}

func issuedTokens(t *testing.T, mod *Module) []dbAccessToken {
	t.Helper()

	var tokens []dbAccessToken
	if err := mod.db.Find(&tokens).Error; err != nil {
		t.Fatalf("list tokens: %v", err)
	}
	return tokens
}

// TestRegisterExpiredRequestProvisionsNothing: a request whose Timeout passes
// with no result is declined; no app is minted and no token issued.
func TestRegisterExpiredRequestProvisionsNothing(t *testing.T) {
	steps := &registerSteps{}
	mod := hostingRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	registrarOf(mod).expire = true
	w := newRecordingWriter()

	if err := register(t, mod, &apphostapi.RegisterRequest{}, w); err != nil {
		t.Fatalf("route: %v", err)
	}

	if got, want := w.refusal(t), apphostmod.ErrRegistrationDeclined.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if got := steps.taken(); len(got) != 0 {
		t.Fatalf("an expired registration took steps %q", got)
	}
	if tokens := issuedTokens(t, mod); len(tokens) != 0 {
		t.Fatalf("an expired registration issued %d tokens", len(tokens))
	}
}

// TestUnclaimedNodeSelfApprovesOrRefuses: a node without a user, or without
// the user module, files no request. With register_auto_approve on, the host
// clause lets the node approve the registration itself: it mints the app
// and answers a token. With the switch off, it declines the
// call with the reason and mints nothing.
func TestUnclaimedNodeSelfApprovesOrRefuses(t *testing.T) {
	for name, unclaim := range map[string]func(*Module){
		"no user":        func(m *Module) { registrarOf(m).owner = nil },
		"no user module": func(m *Module) { m.User = nil },
	} {
		for _, on := range []bool{true, false} {
			t.Run(fmt.Sprintf("%v, switch on %v", name, on), func(t *testing.T) {
				steps := &registerSteps{}
				mod := hostingRegistrar(t)
				mod.config.RegisterAutoApprove = on
				mod.Auth = mintAuth{registerAuth: registerAuth{steps: steps}, host: mod}
				mod.Crypto = registerKeys{steps: steps}
				mod.Objects = registerStore{steps: steps}
				u := registrarOf(mod)
				unclaim(mod)

				answer := registerFrom(t, mod, "", &apphostapi.RegisterRequest{})

				if n := len(u.filed()); n != 0 {
					t.Fatalf("an unclaimed node filed %d requests", n)
				}
				if !on {
					wantDeclined(t, answer, errUnclaimed)
					if got := steps.taken(); len(got) != 0 {
						t.Fatalf("a refused registration took steps %q", got)
					}
					return
				}
				if _, ok := answer.(*apphostapi.AccessToken); !ok {
					t.Fatalf("answered %v; want an access token", answer)
				}
				want := []string{stepStoreKey, stepIndexKey, stepIndexRelay}
				if got := steps.taken(); !slices.Equal(got, want) {
					t.Fatalf("took steps %q; want %q", got, want)
				}
			})
		}
	}
}

// registerFrom routes apphost.register from the web origin, or from a native
// caller when origin is empty, with req as its input, and returns the first
// object it answers.
func registerFrom(t *testing.T, mod *Module, origin string, req *apphostapi.RegisterRequest) astral.Object {
	t.Helper()
	caller := astral.GenerateIdentity()
	q := astral.Launch(query.New(caller, caller, "apphost.register", nil))
	if origin != "" {
		q.Extra.Set(apphostmod.ExtraOriginWeb, origin)
		mod.enRoute.Set(q.Nonce, &queryEnRoute{query: q, cancel: func(error) {}})
	}
	w := newRecordingWriter()
	if err := routeQuerySending(t, mod.OpRegister, q, req, w); err != nil {
		t.Fatalf("route: %v", err)
	}
	return answerOf(t, w)
}

// wantDeclined fails unless answer is the refusal want, which a client still
// matches as ErrRegistrationDeclined.
func wantDeclined(t *testing.T, answer astral.Object, want error) {
	t.Helper()
	msg, ok := answer.(*astral.ErrorMessage)
	if !ok || msg.Error() != want.Error() || !errors.Is(msg, apphostmod.ErrRegistrationDeclined) {
		t.Fatalf("answered %v; want %q", answer, want)
	}
}

// wantToken fails unless answer is an access token.
func wantToken(t *testing.T, answer astral.Object) {
	t.Helper()
	if _, ok := answer.(*apphostapi.AccessToken); !ok {
		t.Fatalf("answered %v; want an access token", answer)
	}
}

// openRegistrations returns count open registration requests of origin and name
// that host filed, each its own entry.
func openRegistrations(host *astral.Identity, origin, name string, count int) (list []astral.Object) {
	for i := range count {
		r := registrationFiledBy(host)
		r.Origin, r.Name, r.RegistrantHash = astral.String8(origin), astral.String8(name), astral.Bytes8{byte(i)}
		list = append(list, r)
	}
	return list
}

// TestRegisterRefusesAboveOpenRequestCapPerNameAndOrigin: while 4
// registration requests of one web origin and app name that this node filed
// are open, a call of that origin and name is declined with the reason and
// files nothing, while a call of another origin or another name files its
// request. A request that timed out, one with a result and one another host
// filed are not open requests of this node.
func TestRegisterRefusesAboveOpenRequestCapPerNameAndOrigin(t *testing.T) {
	const origin, name = "https://player.example", "Player"
	mod := hostingRegistrar(t)
	u := registrarOf(mod)
	self := mod.node.Identity()

	requests := openRegistrations(self, origin, name, maxOpenPerName+2)
	open, expired, answered := requests[:maxOpenPerName], requests[maxOpenPerName].(*apphostapi.SignedRegisterIdentityRequest), requests[maxOpenPerName+1]
	expired.FiledAt = astral.Time(time.Now().Add(-2 * time.Hour))
	expired.Timeout = userapi.RequestDeadline(expired.FiledAt)
	result := &auth.SignedContract{Contract: &auth.Contract{Issuer: self, Subject: astral.GenerateIdentity(), RequestID: entryID(t, answered)}}
	foreign := openRegistrations(astral.GenerateIdentity(), origin, name, 1)
	u.seeded = slices.Concat(open, []astral.Object{expired, answered, result}, foreign)

	wantDeclined(t, registerFrom(t, mod, origin, &apphostapi.RegisterRequest{Name: name}), errNameCap)
	if n := len(u.filed()); n != 0 {
		t.Fatalf("a call over the cap filed %d requests", n)
	}
	wantToken(t, registerFrom(t, mod, "", &apphostapi.RegisterRequest{Name: name}))
	wantToken(t, registerFrom(t, mod, origin, &apphostapi.RegisterRequest{Name: "Recorder"}))

	u.seeded = u.seeded[1:]
	wantToken(t, registerFrom(t, mod, origin, &apphostapi.RegisterRequest{Name: name}))
	if n := len(u.filed()); n != 3 {
		t.Fatalf("filed %d requests; want 3", n)
	}
}

// TestFilerCapStopsNameRotation: a caller that gives each call another app
// name passes the cap per name, until 64 registration requests that this node
// filed are open: then a call of a name with no open request is declined with
// the reason and files nothing.
func TestFilerCapStopsNameRotation(t *testing.T) {
	mod := hostingRegistrar(t)
	u := registrarOf(mod)
	self := mod.node.Identity()
	for i := range maxOpenPerFiler - 1 {
		u.seeded = append(u.seeded, openRegistrations(self, "", fmt.Sprintf("app-%v", i), 1)...)
	}

	wantToken(t, registerFrom(t, mod, "", &apphostapi.RegisterRequest{Name: "rotated-1"}))
	u.seeded = append(u.seeded, openRegistrations(self, "", "app-last", 1)...)
	wantDeclined(t, registerFrom(t, mod, "", &apphostapi.RegisterRequest{Name: "rotated-2"}), errFilerCap)
	if n := len(u.filed()); n != 1 {
		t.Fatalf("filed %d requests; want only the one under the cap", n)
	}
}

// TestProvisionAppSignsAnActionClause: an action clause passes ProvisionApp and is signed into the hosting contract.
func TestProvisionAppSignsAnActionClause(t *testing.T) {
	steps := &registerSteps{}
	mod := hostingRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}

	read := &auth.Clause{Type: astral.String8(objectsapi.ReadObjectAction{}.ObjectType())}
	token, err := mod.ProvisionApp(astral.NewContext(nil), []*auth.Clause{read})
	if err != nil {
		t.Fatalf("ProvisionApp: %v", err)
	}
	if token == nil || token.Identity.IsZero() {
		t.Fatalf("ProvisionApp answered %v; want an access token", token)
	}
	want := []string{stepStoreKey, stepIndexKey, stepIndexRelay}
	if got := steps.taken(); !slices.Equal(got, want) {
		t.Fatalf("ProvisionApp took steps %q; want %q", got, want)
	}
}

// heldStore stores as registerStore does, and stores a hosting contract only
// once release is closed.
type heldStore struct {
	registerStore
	release chan struct{}
}

func (s heldStore) Store(ctx *astral.Context, repo objects.Repository, obj astral.Object) (*astral.ObjectID, error) {
	if _, ok := obj.(*auth.SignedContract); ok {
		<-s.release
		s.steps.record(stepStoreRelay)
	}
	return s.registerStore.Store(ctx, repo, obj)
}

// visibleAuth is mintAuth that passes each hosting contract it indexes to
// visible, as indexing adds the result of a request to SwarmState.
type visibleAuth struct {
	mintAuth
	visible chan *auth.SignedContract
}

func (a visibleAuth) IndexContract(ctx *astral.Context, sc *auth.SignedContract) error {
	err := a.mintAuth.IndexContract(ctx, sc)
	if err == nil && len(sc.HasClause(apphostapi.HostedIdentityRole{}.ObjectType())) > 0 {
		a.visible <- sc
	}
	return err
}

// mintingUser is registrarUser whose SwarmAwait runs the MintApp reactor over
// the request and an Approval by approver, and returns the result as soon as
// it is indexed, while the reactor still mints.
type mintingUser struct {
	*registrarUser
	approver *astral.Identity
	visible  chan *auth.SignedContract
}

func (u *mintingUser) SwarmAwait(ctx *astral.Context, id *astral.ObjectID, _ func(astral.Object)) (astral.Object, error) {
	req := u.filed()[0]
	v := &answerView{entries: []astral.Object{req, &userapi.SignedApproval{Approval: userapi.NewApproval(u.approver, id)}}}
	go u.host.mintApp(ctx, v, req)
	return <-u.visible, nil
}

// TestRegisterAnswersOnceTheMintIsDone: the result of a request is in
// SwarmState once the MintApp reactor indexes it, after the app's key is
// stored and indexed and before the reactor stores the contract, and
// apphost.register answers the token only once the reactor has stored it.
func TestRegisterAnswersOnceTheMintIsDone(t *testing.T) {
	steps := &registerSteps{}
	approver := astral.GenerateIdentity()
	mod := hostingRegistrar(t)
	visible := make(chan *auth.SignedContract, 1)
	mod.Auth = visibleAuth{mintAuth: mintAuth{registerAuth: registerAuth{steps: steps}, host: mod, approvers: []*astral.Identity{approver}}, visible: visible}
	mod.Crypto = registerKeys{steps: steps}
	store := heldStore{registerStore: registerStore{steps: steps}, release: make(chan struct{})}
	mod.Objects = store
	mod.User = &mintingUser{registrarUser: newRegistrarUser(mod), approver: approver, visible: visible}
	w := newRecordingWriter()

	if err := register(t, mod, &apphostapi.RegisterRequest{}, w); err != nil {
		t.Fatalf("route: %v", err)
	}
	// why the wait: the result is visible once it is indexed, and the store of
	// the contract waits for release, so the op has the result while the mint
	// still writes.
	for deadline := time.Now().Add(10 * time.Second); !slices.Contains(steps.taken(), stepIndexRelay); {
		if time.Now().After(deadline) {
			t.Fatal("the reactor indexed no hosting contract")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if w.written() != 0 {
		t.Fatal("apphost.register answered before the mint was done")
	}
	close(store.release)

	if _, ok := answerOf(t, w).(*apphostapi.AccessToken); !ok {
		t.Fatal("apphost.register answered no access token")
	}
	want := []string{stepStoreKey, stepIndexKey, stepIndexRelay, stepStoreRelay}
	if got := steps.taken(); !slices.Equal(got, want) {
		t.Fatalf("apphost.register took steps %q; want %q", got, want)
	}
}

// stepSignIssuer is the step storeAppContract takes before it signs as the
// app, and the first that can refuse.
const stepSignIssuer = "sign hosting contract as issuer"

// contractWrites records, in order, the writes storeAppContract completes,
// and refuses the write of the step that has an error in fail. A refused write
// records nothing.
type contractWrites struct {
	mu     sync.Mutex
	steps  []string
	stored []*auth.SignedContract
	fail   map[string]error
}

func (w *contractWrites) take(step string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.fail[step]; err != nil {
		return err
	}
	w.steps = append(w.steps, step)
	return nil
}

func (w *contractWrites) taken() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.steps)
}

func (w *contractWrites) storedContracts() []*auth.SignedContract {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.stored)
}

type faultyAuth struct {
	hostingSigner
	w *contractWrites
}

func (a faultyAuth) SignIssuer(*astral.Context, *auth.SignedContract) (*cryptoapi.Signature, error) {
	return nil, a.w.take(stepSignIssuer)
}

func (a faultyAuth) IndexContract(*astral.Context, *auth.SignedContract) error {
	return a.w.take(stepIndexRelay)
}

type faultyKeys struct {
	hostingKeys
	w *contractWrites
}

func (k faultyKeys) AddToIndex(astral.Object) error { return k.w.take(stepIndexKey) }

type faultyStore struct {
	hostingStore
	w *contractWrites
}

func (s faultyStore) Store(_ *astral.Context, _ objects.Repository, obj astral.Object) (*astral.ObjectID, error) {
	switch obj := obj.(type) {
	case *cryptoapi.PrivateKey:
		if err := s.w.take(stepStoreKey); err != nil {
			return nil, err
		}
	case *auth.SignedContract:
		if err := s.w.take(stepStoreRelay); err != nil {
			return nil, err
		}
		s.w.mu.Lock()
		s.w.stored = append(s.w.stored, obj)
		s.w.mu.Unlock()
	}
	return &astral.ObjectID{}, nil
}

// contractModule is a registrar whose contract writes record into w and
// refuse as w.fail says.
func contractModule(t *testing.T, w *contractWrites) *Module {
	t.Helper()

	mod := hostingRegistrar(t)
	mod.Auth = faultyAuth{w: w}
	mod.Crypto = faultyKeys{w: w}
	mod.Objects = faultyStore{w: w}
	return mod
}

// TestRegisterStoreAppContractStoresTheContractLast: with every write accepted,
// storeAppContract signs, stores and indexes the key, then indexes and stores
// the hosting contract from this node to the key's identity, and returns the
// contract it stored.
func TestRegisterStoreAppContractStoresTheContractLast(t *testing.T) {
	w := &contractWrites{}
	mod := contractModule(t, w)
	key := secp256k1.New()
	app := secp256k1.Identity(secp256k1.PublicKey(key))
	requestID := &astral.ObjectID{}

	signed, err := mod.storeAppContract(astral.NewContext(nil), key, requestID)
	if err != nil {
		t.Fatalf("storeAppContract: %v", err)
	}

	if !signed.Issuer.IsEqual(mod.node.Identity()) || !signed.Subject.IsEqual(app) {
		t.Fatalf("signed a contract from %v to %v; want from %v to %v", signed.Issuer, signed.Subject, mod.node.Identity(), app)
	}
	if signed.RequestID != requestID {
		t.Fatalf("the contract answers request %v; want %v", signed.RequestID, requestID)
	}
	if err := secp256k1sig.VerifyASN1(secp256k1.PublicKey(key), signed.Contract.SignableHash(), signed.SubjectSig); err != nil {
		t.Fatalf("the subject signature does not verify against the new key: %v", err)
	}
	want := []string{stepSignIssuer, stepStoreKey, stepIndexKey, stepIndexRelay, stepStoreRelay}
	if got := w.taken(); !slices.Equal(got, want) {
		t.Fatalf("storeAppContract took steps %q; want %q", got, want)
	}
	if stored := w.storedContracts(); len(stored) != 1 || stored[0] != signed {
		t.Fatalf("stored contracts %v; want only the one returned", stored)
	}
}

// TestRegisterStoreAppContractStopsAtTheFirstFailure: a write that fails ends
// storeAppContract with its error, and no later write runs: the contract is
// indexed only after its key is stored and indexed, and stored only after it is
// indexed.
func TestRegisterStoreAppContractStopsAtTheFirstFailure(t *testing.T) {
	refused := errors.New("write refused")
	for _, tc := range []struct {
		step string
		want []string
	}{
		{stepSignIssuer, nil},
		{stepStoreKey, []string{stepSignIssuer}},
		{stepIndexKey, []string{stepSignIssuer, stepStoreKey}},
		{stepIndexRelay, []string{stepSignIssuer, stepStoreKey, stepIndexKey}},
		{stepStoreRelay, []string{stepSignIssuer, stepStoreKey, stepIndexKey, stepIndexRelay}},
	} {
		t.Run(tc.step, func(t *testing.T) {
			w := &contractWrites{fail: map[string]error{tc.step: refused}}
			mod := contractModule(t, w)

			signed, err := mod.storeAppContract(astral.NewContext(nil), secp256k1.New(), nil)

			if !errors.Is(err, refused) || signed != nil {
				t.Fatalf("answered (%v, %v); want (nil, %v)", signed, err, refused)
			}
			if got := w.taken(); !slices.Equal(got, tc.want) {
				t.Fatalf("storeAppContract took steps %q; want %q", got, tc.want)
			}
			if stored := w.storedContracts(); len(stored) != 0 {
				t.Fatalf("stored %d contracts; want none", len(stored))
			}
		})
	}
}

// registerInput is the requester's side of an apphost.register channel: it
// answers the bytes it holds, then EOF, and discards writes.
type registerInput struct{ in *bytes.Reader }

func (r registerInput) Read(p []byte) (int, error)  { return r.in.Read(p) }
func (r registerInput) Write(p []byte) (int, error) { return len(p), nil }

// registerInputOf answers obj and then EOF. A nil obj answers EOF at once.
func registerInputOf(t *testing.T, obj astral.Object) registerInput {
	t.Helper()

	var buf bytes.Buffer
	if obj != nil {
		if err := channel.NewSender(&buf).Send(obj); err != nil {
			t.Fatalf("encode %v: %v", obj.ObjectType(), err)
		}
	}
	return registerInput{in: bytes.NewReader(buf.Bytes())}
}

// TestReceiveRegisterRequestReadsTheRequest: the request the requester sends is
// the request that is read.
func TestReceiveRegisterRequestReadsTheRequest(t *testing.T) {
	sent := &apphostapi.RegisterRequest{Name: "notes"}

	got, err := receiveRegisterRequest(channel.New(registerInputOf(t, sent)))

	if err != nil || got == nil || got.Name != sent.Name {
		t.Fatalf("answered (%v, %v); want the request named %q", got, err, sent.Name)
	}
}

// TestReceiveRegisterRequestFailsOnEarlyEOF: a requester that closes before
// sending its request ends the read with io.ErrUnexpectedEOF.
func TestReceiveRegisterRequestFailsOnEarlyEOF(t *testing.T) {
	got, err := receiveRegisterRequest(channel.New(registerInputOf(t, nil)))

	if !errors.Is(err, io.ErrUnexpectedEOF) || got != nil {
		t.Fatalf("answered (%v, %v); want (nil, %v)", got, err, io.ErrUnexpectedEOF)
	}
}

// TestReceiveRegisterRequestRefusesAnotherObject: an object of another type
// ends the read with an error and no request.
func TestReceiveRegisterRequestRefusesAnotherObject(t *testing.T) {
	got, err := receiveRegisterRequest(channel.New(registerInputOf(t, astral.NewString8("hello"))))

	if err == nil || got != nil {
		t.Fatalf("answered (%v, %v); want (nil, an error)", got, err)
	}
}

// refusingUser is registrarUser whose SwarmAdd or SwarmAwait fails with the
// error set.
type refusingUser struct {
	*registrarUser
	addErr, awaitErr error
}

func (u *refusingUser) SwarmAdd(ctx *astral.Context, obj astral.Object) (*astral.ObjectID, error) {
	if u.addErr != nil {
		return nil, u.addErr
	}
	return u.registrarUser.SwarmAdd(ctx, obj)
}

func (u *refusingUser) SwarmAwait(ctx *astral.Context, id *astral.ObjectID, fn func(astral.Object)) (astral.Object, error) {
	if u.awaitErr != nil {
		return nil, u.awaitErr
	}
	return u.registrarUser.SwarmAwait(ctx, id, fn)
}

// unsigningKeys refuses to sign.
type unsigningKeys struct {
	hostingKeys
	err error
}

func (k unsigningKeys) Sign(*astral.Context, *cryptoapi.PublicKey, cryptoapi.SignableTextObject) (*cryptoapi.Signature, error) {
	return nil, k.err
}

// TestRegisterAnswersTheRefusalOfAnyStep: when a step of a registration
// fails, apphost.register answers an error naming the failure, issues no
// token, and a request that failed before it was filed leaves none in the set.
func TestRegisterAnswersTheRefusalOfAnyStep(t *testing.T) {
	refused := errors.New("step refused")
	for _, tc := range []struct {
		name   string
		setup  func(mod *Module)
		wantIn string
		filed  int
	}{
		{"sign the request", func(mod *Module) { mod.Crypto = unsigningKeys{err: refused} }, "sign the registration request", 0},
		{"file the request", func(mod *Module) {
			mod.User = &refusingUser{registrarUser: registrarOf(mod), addErr: refused}
		}, "file the registration request", 0},
		{"await the result", func(mod *Module) {
			mod.User = &refusingUser{registrarUser: registrarOf(mod), awaitErr: refused}
		}, refused.Error(), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mod := hostingRegistrar(t)
			base := registrarOf(mod)
			tc.setup(mod)
			w := newRecordingWriter()

			if err := register(t, mod, &apphostapi.RegisterRequest{}, w); err != nil {
				t.Fatalf("route: %v", err)
			}

			if got := w.refusal(t); !strings.Contains(got, tc.wantIn) || !strings.Contains(got, refused.Error()) {
				t.Fatalf("answered %q; want an error with %q and %q", got, tc.wantIn, refused)
			}
			if n := len(base.filed()); n != tc.filed {
				t.Fatalf("filed %d requests; want %d", n, tc.filed)
			}
			if tokens := issuedTokens(t, mod); len(tokens) != 0 {
				t.Fatalf("a refused registration issued %d tokens", len(tokens))
			}
		})
	}
}

// TestRegisterAnswersAnErrorWhenNoRequestArrives: a requester that sends no
// request is answered with the error of the read, and nothing is filed.
func TestRegisterAnswersAnErrorWhenNoRequestArrives(t *testing.T) {
	mod := hostingRegistrar(t)
	w := newRecordingWriter()

	routeOpen(t, mod.OpRegister, astral.GenerateIdentity(), "apphost.register", w).Close()

	// why: closing the requester also closes w, so w.closed can fire before the
	// op has written its answer.
	deadline := time.Now().Add(10 * time.Second)
	for w.written() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the op never answered")
		}
		time.Sleep(time.Millisecond)
	}

	if got, want := w.refusal(t), io.ErrUnexpectedEOF.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if n := len(registrarOf(mod).filed()); n != 0 {
		t.Fatalf("filed %d requests; want none", n)
	}
}

// TestRegisterMintAppSharesTheContractOfTheApp: MintApp stores the hosting
// contract of a new app, adds it to SwarmState, and returns the app.
func TestRegisterMintAppSharesTheContractOfTheApp(t *testing.T) {
	w := &contractWrites{}
	mod := contractModule(t, w)

	app, err := mod.MintApp(astral.NewContext(nil))
	if err != nil {
		t.Fatalf("MintApp: %v", err)
	}

	stored := w.storedContracts()
	if len(stored) != 1 || !stored[0].Subject.IsEqual(app) {
		t.Fatalf("stored contracts %v; want one with subject %v", stored, app)
	}
	if added := registrarOf(mod).added; len(added) != 1 || added[0] != astral.Object(stored[0]) {
		t.Fatalf("added %v to SwarmState; want the stored contract", added)
	}
}

// TestRegisterMintAppFailsWithItsStep: a failed write of the contract, or the
// failure to add it to SwarmState, ends MintApp with that error and no app.
func TestRegisterMintAppFailsWithItsStep(t *testing.T) {
	refused := errors.New("write refused")

	t.Run("store", func(t *testing.T) {
		mod := contractModule(t, &contractWrites{fail: map[string]error{stepStoreKey: refused}})
		base := registrarOf(mod)

		app, err := mod.MintApp(astral.NewContext(nil))

		if !errors.Is(err, refused) || app != nil {
			t.Fatalf("answered (%v, %v); want (nil, %v)", app, err, refused)
		}
		if added := base.added; len(added) != 0 {
			t.Fatalf("added %v to SwarmState; want nothing", added)
		}
	})
	t.Run("share", func(t *testing.T) {
		mod := contractModule(t, &contractWrites{})
		mod.User = &refusingUser{registrarUser: registrarOf(mod), addErr: refused}

		app, err := mod.MintApp(astral.NewContext(nil))

		if !errors.Is(err, refused) || app != nil {
			t.Fatalf("answered (%v, %v); want (nil, %v)", app, err, refused)
		}
	})
}
