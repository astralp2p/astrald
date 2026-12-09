package apphost

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// The steps apphost.register takes that decide whether a failed registration
// leaves an orphan key: the relay contract entering the auth index, and the key
// entering the store or the crypto index.
const (
	stepIndexRelay = "index relay contract"
	stepStoreKey   = "store key"
	stepIndexKey   = "index key"
	stepSignPermit = "sign permit contract"
)

// registerSteps records, in order, the steps apphost.register takes. It
// refuses to index a relay contract when indexErr is set.
type registerSteps struct {
	mu       sync.Mutex
	steps    []string
	indexErr error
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

// registerAuth signs every contract without checking it, and records the relay
// contract it indexes and every permit contract it signs.
type registerAuth struct {
	serveAppsSigner
	steps *registerSteps
}

func (a registerAuth) IndexContract(_ *astral.Context, sc *auth.SignedContract) error {
	if len(sc.HasPermit(nodes.RelayForAction{}.ObjectType())) == 0 {
		return nil
	}
	if a.steps.indexErr != nil {
		return a.steps.indexErr
	}
	a.steps.record(stepIndexRelay)
	return nil
}

func (a registerAuth) SignContract(*astral.Context, *auth.SignedContract) error {
	a.steps.record(stepSignPermit)
	return nil
}

// registerKeys records every key handed to the crypto index.
type registerKeys struct {
	serveAppsKeys
	steps *registerSteps
}

func (k registerKeys) AddToIndex(obj astral.Object) error {
	if _, ok := obj.(*crypto.PrivateKey); ok {
		k.steps.record(stepIndexKey)
	}
	return nil
}

// registerStore records every key it stores and keeps nothing.
type registerStore struct {
	serveAppsStore
	steps *registerSteps
}

func (s registerStore) Store(_ *astral.Context, _ objectsmod.Repository, obj astral.Object) (*astral.ObjectID, error) {
	if _, ok := obj.(*crypto.PrivateKey); ok {
		s.steps.record(stepStoreKey)
	}
	return &astral.ObjectID{}, nil
}

// registerWith answers a module that completes apphost.register and records
// its steps in steps.
func registerWith(t *testing.T, steps *registerSteps) *Module {
	t.Helper()

	mod := serveAppsRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}

	w := newRecordingWriter()
	if err := register(t, mod, &apphost.RegisterRequest{}, w); err != nil {
		t.Fatalf("apphost.register refused: %v", err)
	}
	awaitServeAppsClose(t, w)

	return mod
}

// TestRegisterIndexesTheRelayContractBeforeTheKey: the key apphost.register
// mints enters the store and the crypto index only once its relay contract to
// the node is indexed. The contract of the hosting permits follows.
func TestRegisterIndexesTheRelayContractBeforeTheKey(t *testing.T) {
	steps := &registerSteps{}
	registerWith(t, steps)

	want := []string{stepIndexRelay, stepStoreKey, stepIndexKey, stepSignPermit}
	if got := steps.taken(); !slices.Equal(got, want) {
		t.Fatalf("apphost.register took steps %q; want %q", got, want)
	}
}

// unusedUser is a user module that registration must not call.
// note: the embedded nil interface panics on any method.
type unusedUser struct{ usermod.Module }

// TestRegisterPushesNothing: the provisioning of apphost.register indexes the
// new app's relay contract and issues the token, and pushes the contract to no
// sibling: it calls nothing on the user module, and nothing but Store and
// WriteDefault on the objects module. A sibling learns the contract through
// the swarm state.
// why provisionApp and not the op: the op recovers a panic, and the push ran
// after the token was issued.
func TestRegisterPushesNothing(t *testing.T) {
	steps := &registerSteps{}
	mod := serveAppsRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}
	mod.User = unusedUser{}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("apphost.register called the user module or pushed: %v", r)
		}
	}()

	token, err := mod.provisionApp(astral.NewContext(nil), nil, nil)
	if err != nil || token == nil {
		t.Fatalf("provisioning answered token %v, error %v; want a token", token, err)
	}
	if !slices.Contains(steps.taken(), stepIndexRelay) {
		t.Fatalf("apphost.register took steps %q; want the relay contract indexed", steps.taken())
	}
}

// TestRegisterLeavesNoKeyWhenTheRelayContractFails injects a failure between
// minting the key and indexing its relay contract: the registration stores and
// indexes no key, and issues no token.
func TestRegisterLeavesNoKeyWhenTheRelayContractFails(t *testing.T) {
	steps := &registerSteps{indexErr: errors.New("index refused")}
	mod := registerWith(t, steps)

	if got := steps.taken(); len(got) != 0 {
		t.Fatalf("a failed relay contract left steps %q; want no key stored or indexed", got)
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

func (u *registrarUser) SwarmAdd(_ *astral.Context, obj astral.Object) (*astral.ObjectID, error) {
	r, ok := obj.(*user.SignedApphostRegisterIdentityRequest)
	if !ok {
		return nil, astral.NewErrUnexpectedObject(obj)
	}
	id, err := astral.ResolveObjectID(r)
	if err != nil {
		return nil, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.added = append(u.added, r)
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
func (u *registrarUser) filed() (filed []*user.SignedApphostRegisterIdentityRequest) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, obj := range u.added {
		if r, ok := obj.(*user.SignedApphostRegisterIdentityRequest); ok {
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
	awaitServeAppsClose(t, w)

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
func registerToken(t *testing.T, mod *Module, queryString string, req *apphost.RegisterRequest) *apphost.AccessToken {
	t.Helper()
	w := newRecordingWriter()
	if err := routeSending(t, mod.OpRegister, astral.GenerateIdentity(), queryString, req, w); err != nil {
		t.Fatalf("route %v: %v", queryString, err)
	}
	answer := answerOf(t, w)
	token, ok := answer.(*apphost.AccessToken)
	if !ok {
		t.Fatalf("%v answered %v; want an access token", queryString, answer)
	}
	return token
}

// TestRegisterFilesOneRequestAndReturnsToken: apphost.register files one
// registration request that this node files and signs, answerable for an
// hour, and answers a token of the app its result names.
func TestRegisterFilesOneRequestAndReturnsToken(t *testing.T) {
	mod := serveAppsRegistrar(t)
	u := registrarOf(mod)

	token := registerToken(t, mod, "apphost.register", &apphost.RegisterRequest{})

	filed := u.filed()
	if len(filed) != 1 {
		t.Fatalf("filed %d requests; want 1", len(filed))
	}
	r := filed[0]
	if !r.FiledBy.IsEqual(mod.node.Identity()) || r.FiledBySig == nil || !user.ValidRequestTimeout(r.FiledAt, r.Timeout) {
		t.Fatalf("filed a request by %v, signed %v, from %v to %v; want one this node signs, answerable for an hour",
			r.FiledBy, r.FiledBySig != nil, r.FiledAt, r.Timeout)
	}
	if app := u.resultOf(entryID(t, r)).Issuer; !token.Identity.IsEqual(app) {
		t.Fatalf("answered a token of %v; want the app %v of the result", token.Identity, app)
	}
}

// TestRepeatedCallWithSameNonceReattaches: a second call that presents the
// nonce of the first re-attaches to the request the first filed, which holds
// the SHA-256 of the nonce, and receives another token of the same app.
func TestRepeatedCallWithSameNonceReattaches(t *testing.T) {
	mod := serveAppsRegistrar(t)

	first := registerToken(t, mod, "apphost.register?nonce=k7m2q5x9", &apphost.RegisterRequest{})
	second := registerToken(t, mod, "apphost.register?nonce=k7m2q5x9", &apphost.RegisterRequest{})

	filed := registrarOf(mod).filed()
	if len(filed) != 1 {
		t.Fatalf("two calls with one nonce filed %d requests; want 1", len(filed))
	}
	if want := sha256.Sum256([]byte("k7m2q5x9")); !bytes.Equal(filed[0].RegistrantHash, want[:]) {
		t.Fatalf("the request holds the registrant hash %x; want %x", filed[0].RegistrantHash, want)
	}
	if !second.Identity.IsEqual(first.Identity) || second.Token == first.Token {
		t.Fatalf("the calls received tokens of %v and %v; want two tokens of one app", first.Identity, second.Identity)
	}
}

// TestCallWithOtherNonceFilesOwnRequestAndNeverGetsTheToken: while the
// request of one nonce is open, a call with another nonce files a request of
// its own and receives a token of another app, and the first nonce still
// re-attaches to its own request.
func TestCallWithOtherNonceFilesOwnRequestAndNeverGetsTheToken(t *testing.T) {
	mod := serveAppsRegistrar(t)

	owner := registerToken(t, mod, "apphost.register?nonce=k7m2q5x9", &apphost.RegisterRequest{})
	other := registerToken(t, mod, "apphost.register?nonce=p3w8z1c6", &apphost.RegisterRequest{})
	again := registerToken(t, mod, "apphost.register?nonce=k7m2q5x9", &apphost.RegisterRequest{})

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
	const nonce = "k7m2q5x9"
	for name, seed := range map[string]func(self *astral.Identity) *user.SignedApphostRegisterIdentityRequest{
		"timed out": func(self *astral.Identity) *user.SignedApphostRegisterIdentityRequest {
			r := registrationFiledBy(self)
			r.FiledAt = astral.Time(time.Now().Add(-2 * time.Hour))
			r.Timeout = user.RequestDeadline(r.FiledAt)
			return r
		},
		"filed by another node": func(*astral.Identity) *user.SignedApphostRegisterIdentityRequest {
			return registrationFiledBy(astral.GenerateIdentity())
		},
	} {
		t.Run(name, func(t *testing.T) {
			mod := serveAppsRegistrar(t)
			u := registrarOf(mod)
			seeded := seed(mod.node.Identity())
			hash := sha256.Sum256([]byte(nonce))
			seeded.RegistrantHash = hash[:]
			u.seeded = []astral.Object{seeded}

			registerToken(t, mod, "apphost.register?nonce="+nonce, &apphost.RegisterRequest{})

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
	mod := serveAppsRegistrar(t)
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

	const q = "apphost.register?nonce=k7m2q5x9"
	first, second := newRecordingWriter(), newRecordingWriter()
	if err := routeSending(t, mod.OpRegister, astral.GenerateIdentity(), q, &apphost.RegisterRequest{}, first); err != nil {
		t.Fatalf("route the first call: %v", err)
	}
	if !entered(10 * time.Second) {
		t.Fatal("the first call never looked for an open request")
	}
	if err := routeSending(t, mod.OpRegister, astral.GenerateIdentity(), q, &apphost.RegisterRequest{}, second); err != nil {
		t.Fatalf("route the second call: %v", err)
	}
	// why the wait: a second call that is not held back looks for an open
	// request while the first has filed none.
	entered(500 * time.Millisecond)
	close(u.release)

	a, okA := answerOf(t, first).(*apphost.AccessToken)
	b, okB := answerOf(t, second).(*apphost.AccessToken)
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
	mod := serveAppsRegistrar(t)

	apps := map[string]bool{}
	for _, q := range []string{"apphost.register", "apphost.register", "apphost.register?nonce="} {
		apps[registerToken(t, mod, q, &apphost.RegisterRequest{}).Identity.String()] = true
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

// TestRegisterFillsNameAndOriginOfTheRequest: the request carries the name the
// app gives itself, the web origin of the caller, and the VFS asks of the
// call, and the app is provisioned as the request asks.
func TestRegisterFillsNameAndOriginOfTheRequest(t *testing.T) {
	mod := serveAppsRegistrar(t)
	rec := &recordingVFS{}
	mod.VFS = rec
	caller := astral.GenerateIdentity()
	q := astral.Launch(query.New(caller, caller, "apphost.register", nil))
	q.Extra.Set(apphostmod.ExtraOriginWeb, "https://player.example")
	mod.enRoute.Set(q.Nonce, &queryEnRoute{query: q, cancel: func(error) {}})
	w := newRecordingWriter()

	req := &apphost.RegisterRequest{Name: "Player", Evaluator: astral.NewBool(false)}
	if err := routeQuerySending(t, mod.OpRegister, q, req, w); err != nil {
		t.Fatalf("route: %v", err)
	}
	if _, ok := answerOf(t, w).(*apphost.AccessToken); !ok {
		t.Fatal("apphost.register answered no access token")
	}

	filed := registrarOf(mod).filed()
	if len(filed) != 1 {
		t.Fatalf("filed %d requests; want 1", len(filed))
	}
	r := filed[0]
	if r.Name != "Player" || r.Origin != "https://player.example" || !r.RequestsVFS || r.RequestsEvaluator {
		t.Fatalf("filed name %q, origin %q, VFS %v, evaluator %v; want Player, https://player.example, true, false",
			r.Name, r.Origin, r.RequestsVFS, r.RequestsEvaluator)
	}
	if len(rec.ids) != 1 || len(rec.evaluators) != 0 {
		t.Fatalf("created %d VFSes and named %d evaluators; want 1 and none", len(rec.ids), len(rec.evaluators))
	}
}

// TestRegisterStillAppliesGrantPermitsLocally: once the request has its
// result, the node signs the hosting permits and the asked-for grant permits,
// with Delegation zero, into one node→app contract of the new app, and
// ignores the asked-for contract permits.
func TestRegisterStillAppliesGrantPermitsLocally(t *testing.T) {
	mod := serveAppsRegistrar(t)
	signer := permitSigner{signed: make(chan *auth.Contract, 4)}
	mod.Auth = signer

	token := registerToken(t, mod, "apphost.register", &apphost.RegisterRequest{
		GrantPermits:    []*auth.Permit{{Action: "mod.user.see_swarm_action", Delegation: 2}},
		ContractPermits: []*auth.Permit{sudoPermit(), {Action: astral.String8(auth.SeeObjectsAction{}.ObjectType())}},
	})

	if len(signer.signed) != 1 {
		t.Fatalf("signed %d permit contracts; want 1", len(signer.signed))
	}
	c := <-signer.signed
	if !c.Issuer.IsEqual(mod.node.Identity()) || !c.Subject.IsEqual(token.Identity) {
		t.Fatalf("the permit contract runs %v -> %v; want the node -> %v", c.Issuer, c.Subject, token.Identity)
	}
	want := []string{auth.ServeAppsAction{}.ObjectType(), auth.UseBlueprintsAction{}.ObjectType(), "mod.user.see_swarm_action"}
	if got := actions(c.Permits); !slices.Equal(got, want) {
		t.Fatalf("the permit contract holds %v; want %v", got, want)
	}
	if d := c.Permits[2].Delegation; d != 0 {
		t.Fatalf("the grant permit was signed with Delegation %d; want 0", d)
	}
}

// TestRegisterRefusesNetworkOrigin: a caller over a link is refused before
// any request is filed, nonce or not, and no app is minted.
func TestRegisterRefusesNetworkOrigin(t *testing.T) {
	mod := serveAppsRegistrar(t)
	caller := astral.GenerateIdentity()
	q := astral.Launch(query.New(caller, caller, "apphost.register?nonce=k7m2q5x9", nil))
	q.Extra.Set("origin", astral.OriginNetwork)
	w := newRecordingWriter()

	if err := routeQuerySending(t, mod.OpRegister, q, &apphost.RegisterRequest{}, w); err != nil {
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
	mod := serveAppsRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	registrarOf(mod).expire = true
	w := newRecordingWriter()

	if err := register(t, mod, &apphost.RegisterRequest{}, w); err != nil {
		t.Fatalf("route: %v", err)
	}

	if got, want := w.refusal(t), apphost.ErrRegistrationDeclined.Error(); got != want {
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
// the user module, files no request. With register_self_approve on, the host
// clause lets the node approve the registration itself: it mints the app,
// creates its VFS and answers a token. With the switch off, it declines the
// call with the reason and mints nothing.
func TestUnclaimedNodeSelfApprovesOrRefuses(t *testing.T) {
	for name, unclaim := range map[string]func(*Module){
		"no user":        func(m *Module) { registrarOf(m).owner = nil },
		"no user module": func(m *Module) { m.User = nil },
	} {
		for _, on := range []bool{true, false} {
			t.Run(fmt.Sprintf("%v, switch on %v", name, on), func(t *testing.T) {
				steps := &registerSteps{}
				mod := serveAppsRegistrar(t)
				mod.config.RegisterSelfApprove = on
				mod.Auth = mintAuth{registerAuth: registerAuth{steps: steps}, host: mod}
				mod.Crypto = registerKeys{steps: steps}
				mod.Objects = registerStore{steps: steps}
				rec := &recordingVFS{}
				mod.VFS = rec
				u := registrarOf(mod)
				unclaim(mod)

				answer := registerFrom(t, mod, "", &apphost.RegisterRequest{})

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
				token, ok := answer.(*apphost.AccessToken)
				if !ok {
					t.Fatalf("answered %v; want an access token", answer)
				}
				want := []string{stepIndexRelay, stepStoreKey, stepIndexKey, stepSignPermit}
				if got := steps.taken(); !slices.Equal(got, want) {
					t.Fatalf("took steps %q; want %q", got, want)
				}
				if len(rec.ids) != 1 || !rec.ids[0].IsEqual(token.Identity) {
					t.Fatalf("created the VFSes of %v; want the VFS of %v", rec.ids, token.Identity)
				}
			})
		}
	}
}

// registerFrom routes apphost.register from the web origin, or from a native
// caller when origin is empty, with req as its input, and returns the first
// object it answers.
func registerFrom(t *testing.T, mod *Module, origin string, req *apphost.RegisterRequest) astral.Object {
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
	if !ok || msg.Error() != want.Error() || !errors.Is(msg, apphost.ErrRegistrationDeclined) {
		t.Fatalf("answered %v; want %q", answer, want)
	}
}

// wantToken fails unless answer is an access token.
func wantToken(t *testing.T, answer astral.Object) {
	t.Helper()
	if _, ok := answer.(*apphost.AccessToken); !ok {
		t.Fatalf("answered %v; want an access token", answer)
	}
}

// openRequests returns count open registration requests of origin and name
// that host filed, each its own entry.
func openRequests(host *astral.Identity, origin, name string, count int) (list []astral.Object) {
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
	mod := serveAppsRegistrar(t)
	u := registrarOf(mod)
	self := mod.node.Identity()

	requests := openRequests(self, origin, name, maxOpenPerName+2)
	open, expired, answered := requests[:maxOpenPerName], requests[maxOpenPerName].(*user.SignedApphostRegisterIdentityRequest), requests[maxOpenPerName+1]
	expired.FiledAt = astral.Time(time.Now().Add(-2 * time.Hour))
	expired.Timeout = user.RequestDeadline(expired.FiledAt)
	result := &auth.SignedContract{Contract: &auth.Contract{Issuer: astral.GenerateIdentity(), Subject: self, RequestID: entryID(t, answered)}}
	foreign := openRequests(astral.GenerateIdentity(), origin, name, 1)
	u.seeded = slices.Concat(open, []astral.Object{expired, answered, result}, foreign)

	wantDeclined(t, registerFrom(t, mod, origin, &apphost.RegisterRequest{Name: name}), errNameCap)
	if n := len(u.filed()); n != 0 {
		t.Fatalf("a call over the cap filed %d requests", n)
	}
	wantToken(t, registerFrom(t, mod, "", &apphost.RegisterRequest{Name: name}))
	wantToken(t, registerFrom(t, mod, origin, &apphost.RegisterRequest{Name: "Recorder"}))

	u.seeded = u.seeded[1:]
	wantToken(t, registerFrom(t, mod, origin, &apphost.RegisterRequest{Name: name}))
	if n := len(u.filed()); n != 3 {
		t.Fatalf("filed %d requests; want 3", n)
	}
}

// TestFilerCapStopsNameRotation: a caller that gives each call another app
// name passes the cap per name, until 64 registration requests that this node
// filed are open: then a call of a name with no open request is declined with
// the reason and files nothing.
func TestFilerCapStopsNameRotation(t *testing.T) {
	mod := serveAppsRegistrar(t)
	u := registrarOf(mod)
	self := mod.node.Identity()
	for i := range maxOpenPerFiler - 1 {
		u.seeded = append(u.seeded, openRequests(self, "", fmt.Sprintf("app-%v", i), 1)...)
	}

	wantToken(t, registerFrom(t, mod, "", &apphost.RegisterRequest{Name: "rotated-1"}))
	u.seeded = append(u.seeded, openRequests(self, "", "app-last", 1)...)
	wantDeclined(t, registerFrom(t, mod, "", &apphost.RegisterRequest{Name: "rotated-2"}), errFilerCap)
	if n := len(u.filed()); n != 1 {
		t.Fatalf("filed %d requests; want only the one under the cap", n)
	}
}

// sudoPermit is an unconstrained mod.auth.sudo_action permit.
func sudoPermit() *auth.Permit {
	return &auth.Permit{Action: astral.String8(auth.SudoAction{}.ObjectType())}
}

// TestRegisterRefusesANodePermitAsGrant: the node signs the grant permits
// into the node->app contract, so a request whose grant permits name
// mod.auth.sudo_action or mod.nodes.relay_for_action is declined before a
// request is filed or anything is written.
func TestRegisterRefusesANodePermitAsGrant(t *testing.T) {
	for name, grant := range map[string][]*auth.Permit{
		"sudo":      {sudoPermit()},
		"relay for": permits("mod.user.see_swarm_action", nodes.RelayForAction{}.ObjectType()),
	} {
		t.Run(name, func(t *testing.T) {
			steps := &registerSteps{}
			mod := serveAppsRegistrar(t)
			mod.Auth = registerAuth{steps: steps}
			w := newRecordingWriter()

			if err := register(t, mod, &apphost.RegisterRequest{GrantPermits: grant}, w); err != nil {
				t.Fatalf("route: %v", err)
			}

			if got, want := w.refusal(t), apphost.ErrRegistrationDeclined.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}
			if n := len(registrarOf(mod).filed()); n != 0 {
				t.Fatalf("a refused registration filed %d requests", n)
			}
			if got := steps.taken(); len(got) != 0 {
				t.Fatalf("a refused registration took steps %q", got)
			}
		})
	}
}

// TestRegisterRefusesGrantPermitsFromAWebOrigin: the approver does not see
// the grant permits, so a call from a web origin that asks for one is
// declined before a request is filed or anything is written.
func TestRegisterRefusesGrantPermitsFromAWebOrigin(t *testing.T) {
	steps := &registerSteps{}
	mod := serveAppsRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	caller := astral.GenerateIdentity()
	q := astral.Launch(query.New(caller, caller, "apphost.register", nil))
	q.Extra.Set(apphostmod.ExtraOriginWeb, "https://player.example")
	mod.enRoute.Set(q.Nonce, &queryEnRoute{query: q, cancel: func(error) {}})
	w := newRecordingWriter()

	req := &apphost.RegisterRequest{GrantPermits: permits("mod.user.see_swarm_action")}
	if err := routeQuerySending(t, mod.OpRegister, q, req, w); err != nil {
		t.Fatalf("route: %v", err)
	}

	if got, want := w.refusal(t), apphost.ErrRegistrationDeclined.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if n := len(registrarOf(mod).filed()); n != 0 {
		t.Fatalf("a refused registration filed %d requests", n)
	}
	if got := steps.taken(); len(got) != 0 {
		t.Fatalf("a refused registration took steps %q", got)
	}
}

// TestUndelegableZeroesTheHopCount: a grant permit enters the node->app
// contract with Delegation zero, and the permit the decision holds is left as
// it was.
func TestUndelegableZeroesTheHopCount(t *testing.T) {
	asked := &auth.Permit{Action: "mod.user.see_swarm_action", Delegation: 2}
	got := undelegable([]*auth.Permit{asked, nil})
	if len(got) != 1 || got[0].Delegation != 0 || got[0].Action != asked.Action {
		t.Fatalf("undelegable answered %+v; want one permit with Delegation 0", got)
	}
	if asked.Delegation != 2 {
		t.Fatal("undelegable changed the decision's permit")
	}
}

// TestProvisionAppSignsASudoContractPermit: sys.register_manager provisions the
// manager through ProvisionApp, which asks no register policy, so a
// mod.auth.sudo_action contract permit is signed into its node->app contract.
func TestProvisionAppSignsASudoContractPermit(t *testing.T) {
	steps := &registerSteps{}
	mod := serveAppsRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}

	token, err := mod.ProvisionApp(astral.NewContext(nil), nil, []*auth.Permit{sudoPermit()})
	if err != nil {
		t.Fatalf("ProvisionApp: %v", err)
	}
	if token == nil || token.Identity.IsZero() {
		t.Fatalf("ProvisionApp answered %v; want an access token", token)
	}
	want := []string{stepIndexRelay, stepStoreKey, stepIndexKey, stepSignPermit}
	if got := steps.taken(); !slices.Equal(got, want) {
		t.Fatalf("ProvisionApp took steps %q; want %q", got, want)
	}
}

// heldKeys records keys as registerKeys does, once release is closed.
type heldKeys struct {
	registerKeys
	release chan struct{}
}

func (k heldKeys) AddToIndex(obj astral.Object) error {
	<-k.release
	return k.registerKeys.AddToIndex(obj)
}

// visibleAuth is mintAuth that passes each relay contract it indexes to
// visible, as indexing adds the result of a request to SwarmState.
type visibleAuth struct {
	mintAuth
	visible chan *auth.SignedContract
}

func (a visibleAuth) IndexContract(ctx *astral.Context, sc *auth.SignedContract) error {
	err := a.mintAuth.IndexContract(ctx, sc)
	if err == nil && len(sc.HasPermit(nodes.RelayForAction{}.ObjectType())) > 0 {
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
	v := &answerView{entries: []astral.Object{req, &user.SignedApproval{Approval: user.NewApproval(u.approver, id)}}}
	go u.host.mintApp(ctx, v, req)
	return <-u.visible, nil
}

// TestRegisterSignsAsTheAppOnceTheMintHoldsItsKey: the result of a request is
// in SwarmState once the MintApp reactor indexes it, before the app's key is
// indexed, and apphost.register signs the node->app contract, which needs the
// key, only after the reactor has indexed it.
func TestRegisterSignsAsTheAppOnceTheMintHoldsItsKey(t *testing.T) {
	steps := &registerSteps{}
	approver := astral.GenerateIdentity()
	mod := serveAppsRegistrar(t)
	visible := make(chan *auth.SignedContract, 1)
	mod.Auth = visibleAuth{mintAuth: mintAuth{registerAuth: registerAuth{steps: steps}, host: mod, approvers: []*astral.Identity{approver}}, visible: visible}
	keys := heldKeys{registerKeys: registerKeys{steps: steps}, release: make(chan struct{})}
	mod.Crypto = keys
	mod.Objects = registerStore{steps: steps}
	mod.User = &mintingUser{registrarUser: newRegistrarUser(mod), approver: approver, visible: visible}
	w := newRecordingWriter()

	if err := register(t, mod, &apphost.RegisterRequest{}, w); err != nil {
		t.Fatalf("route: %v", err)
	}
	// why the wait: the key is stored once the result is indexed, and its
	// index waits for release, so the op has the result and no key.
	for deadline := time.Now().Add(10 * time.Second); !slices.Contains(steps.taken(), stepStoreKey); {
		if time.Now().After(deadline) {
			t.Fatal("the reactor stored no key")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	close(keys.release)

	if _, ok := answerOf(t, w).(*apphost.AccessToken); !ok {
		t.Fatal("apphost.register answered no access token")
	}
	want := []string{stepIndexRelay, stepStoreKey, stepIndexKey, stepSignPermit}
	if got := steps.taken(); !slices.Equal(got, want) {
		t.Fatalf("apphost.register took steps %q; want %q", got, want)
	}
}
