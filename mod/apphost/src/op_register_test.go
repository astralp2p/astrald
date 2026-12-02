package apphost

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/policy"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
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

// registerSteps records, in order, the steps apphost.register takes, the
// authorizer assignments it records and the relay contracts it stores. Each
// error field makes one write refuse: indexErr indexing a relay contract,
// setErr an assignment, signErr signing a contract as its subject, storeKeyErr
// storing a key, indexKeyErr indexing a key, and storeRelayErr storing a relay
// contract. A refused write records nothing.
type registerSteps struct {
	mu            sync.Mutex
	steps         []string
	assigned      []*auth.AuthorizerAssignment
	relays        []*auth.SignedContract
	indexErr      error
	setErr        error
	signErr       error
	storeKeyErr   error
	indexKeyErr   error
	storeRelayErr error
}

func (r *registerSteps) storeRelay(sc *auth.SignedContract) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.relays = append(r.relays, sc)
}

func (r *registerSteps) storedRelays() []*auth.SignedContract {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.relays)
}

func (r *registerSteps) assign(a *auth.AuthorizerAssignment) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.assigned = append(r.assigned, a)
}

func (r *registerSteps) assignments() []*auth.AuthorizerAssignment {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.assigned)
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

func (a registerAuth) SignSubject(*astral.Context, *auth.SignedContract) (*crypto.Signature, error) {
	return nil, a.steps.signErr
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

func (a registerAuth) SetAuthorizer(_ *astral.Context, assignment *auth.AuthorizerAssignment) error {
	if a.steps.setErr != nil {
		return a.steps.setErr
	}
	a.steps.assign(assignment)
	return nil
}

// registerKeys records every key handed to the crypto index.
type registerKeys struct {
	cryptomod.Module
	steps *registerSteps
}

func (k registerKeys) AddToIndex(obj astral.Object) error {
	if _, ok := obj.(*crypto.PrivateKey); !ok {
		return nil
	}
	if k.steps.indexKeyErr != nil {
		return k.steps.indexKeyErr
	}
	k.steps.record(stepIndexKey)
	return nil
}

// registerStore records every key and relay contract it stores and keeps
// nothing.
type registerStore struct {
	serveAppsStore
	steps *registerSteps
}

func (s registerStore) Store(_ *astral.Context, _ objectsmod.Repository, obj astral.Object) (*astral.ObjectID, error) {
	switch obj := obj.(type) {
	case *crypto.PrivateKey:
		if s.steps.storeKeyErr != nil {
			return nil, s.steps.storeKeyErr
		}
		s.steps.record(stepStoreKey)
	case *auth.SignedContract:
		if len(obj.HasPermit(nodes.RelayForAction{}.ObjectType())) == 0 {
			break
		}
		if s.steps.storeRelayErr != nil {
			return nil, s.steps.storeRelayErr
		}
		s.steps.storeRelay(obj)
	}
	return &astral.ObjectID{}, nil
}

// registerWith answers a module that completes apphost.register and records
// its steps in steps.
func registerWith(t *testing.T, steps *registerSteps) *Module {
	t.Helper()

	mod := opRegisterModule(t, steps)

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

// delegatedRegistrar is a registrar whose registration policy is delegated to
// node, which answers one question.
func delegatedRegistrar(t *testing.T, steps *registerSteps, node *delegateNode) *Module {
	t.Helper()

	mod := opRegisterModule(t, steps)
	mod.node = node

	d := &policy.Delegate{Identity: astral.GenerateIdentity(), Operation: "control.decide_app_register"}
	if err := mod.policy.AppRegister.Set(astral.NewContext(nil), d); err != nil {
		t.Fatalf("set delegate: %v", err)
	}
	return mod
}

func issuedTokens(t *testing.T, mod *Module) []dbAccessToken {
	t.Helper()

	var tokens []dbAccessToken
	if err := mod.db.Find(&tokens).Error; err != nil {
		t.Fatalf("list tokens: %v", err)
	}
	return tokens
}

// TestRegisterRefusedProvisionsNothing: the query is accepted before the
// policy decides, so a refusal answers an error object; it mints no key and
// issues no token.
func TestRegisterRefusedProvisionsNothing(t *testing.T) {
	steps := &registerSteps{}
	mod := delegatedRegistrar(t, steps, refusingNode())
	w := newRecordingWriter()

	if err := register(t, mod, &apphost.RegisterRequest{}, w); err != nil {
		t.Fatalf("a delegated registration was rejected before the decision: %v", err)
	}
	awaitServeAppsClose(t, w)

	if w.written() == 0 {
		t.Fatal("a refused registration answered nothing")
	}
	if got := steps.taken(); len(got) != 0 {
		t.Fatalf("a refused registration took steps %q", got)
	}
	if tokens := issuedTokens(t, mod); len(tokens) != 0 {
		t.Fatalf("a refused registration issued %d tokens", len(tokens))
	}
}

// TestRegisterRecordsTheDecisionsAuthorizers: the assignments a delegate names
// are recorded with the new identity as actor, after the key is in place and
// before the token is issued; the delegate's own copy stays actor-less.
func TestRegisterRecordsTheDecisionsAuthorizers(t *testing.T) {
	steps := &registerSteps{}
	named := &auth.AuthorizerAssignment{Action: "mod.auth.see_objects_action", Endpoint: "astral://control-plane:control.authorize"}
	mod := delegatedRegistrar(t, steps, newDelegateNode(&apphost.AppRegisterDecision{
		Allow:       true,
		Authorizers: []*auth.AuthorizerAssignment{named},
	}))
	w := newRecordingWriter()

	if err := register(t, mod, &apphost.RegisterRequest{}, w); err != nil {
		t.Fatalf("apphost.register refused: %v", err)
	}
	awaitServeAppsClose(t, w)

	tokens := issuedTokens(t, mod)
	if len(tokens) != 1 {
		t.Fatalf("issued %d tokens, want one", len(tokens))
	}
	assigned := steps.assignments()
	if len(assigned) != 1 {
		t.Fatalf("recorded %d assignments, want one", len(assigned))
	}
	if assigned[0].Action != named.Action || assigned[0].Endpoint != named.Endpoint {
		t.Fatalf("recorded %+v, want the delegate's assignment", assigned[0])
	}
	if assigned[0].Actor == nil || !assigned[0].Actor.IsEqual(tokens[0].Identity) {
		t.Fatalf("recorded actor %v, want the new identity %v", assigned[0].Actor, tokens[0].Identity)
	}
	if named.Actor != nil {
		t.Fatal("the delegate's assignment was changed in place")
	}
	if want := []string{stepIndexRelay, stepStoreKey, stepIndexKey}; !slices.Equal(steps.taken(), want) {
		t.Fatalf("apphost.register took steps %q; want %q", steps.taken(), want)
	}
}

// TestRegisterIssuesNoTokenWhenAnAuthorizerFails: an assignment the auth
// module cannot record fails the registration after the identity exists, and
// no token is issued.
func TestRegisterIssuesNoTokenWhenAnAuthorizerFails(t *testing.T) {
	steps := &registerSteps{setErr: errors.New("endpoint names no transport")}
	mod := delegatedRegistrar(t, steps, newDelegateNode(&apphost.AppRegisterDecision{
		Allow:       true,
		Authorizers: []*auth.AuthorizerAssignment{{Action: "mod.auth.see_objects_action", Endpoint: "ftp://nowhere"}},
	}))
	w := newRecordingWriter()

	if err := register(t, mod, &apphost.RegisterRequest{}, w); err != nil {
		t.Fatalf("apphost.register refused: %v", err)
	}
	awaitServeAppsClose(t, w)

	if tokens := issuedTokens(t, mod); len(tokens) != 0 {
		t.Fatalf("a failed assignment issued %d tokens", len(tokens))
	}
	if w.written() == 0 {
		t.Fatal("a failed assignment answered nothing")
	}
}

// TestRegisterRefusesADecisionNamingAnActor: the node names the actor, so a
// delegate that names one has sent a decision the node cannot apply.
func TestRegisterRefusesADecisionNamingAnActor(t *testing.T) {
	steps := &registerSteps{}
	mod := delegatedRegistrar(t, steps, newDelegateNode(&apphost.AppRegisterDecision{
		Allow: true,
		Authorizers: []*auth.AuthorizerAssignment{{
			Action: "mod.auth.see_objects_action", Endpoint: "astral://control-plane:control.authorize", Actor: astral.GenerateIdentity(),
		}},
	}))
	w := newRecordingWriter()

	if err := register(t, mod, &apphost.RegisterRequest{}, w); err != nil {
		t.Fatalf("apphost.register rejected before the decision: %v", err)
	}
	awaitServeAppsClose(t, w)

	if got := steps.taken(); len(got) != 0 {
		t.Fatalf("a refused registration took steps %q", got)
	}
	if tokens := issuedTokens(t, mod); len(tokens) != 0 {
		t.Fatalf("a refused registration issued %d tokens", len(tokens))
	}
}

// sudoPermit is an unconstrained mod.auth.sudo_action permit.
func sudoPermit() *auth.Permit {
	return &auth.Permit{Action: astral.String8(auth.SudoAction{}.ObjectType())}
}

// TestRegisterRefusesASudoContractPermit: a decision whose contract permits
// name mod.auth.sudo_action is declined; the node mints no identity, signs no
// contract and issues no token.
func TestRegisterRefusesASudoContractPermit(t *testing.T) {
	for name, contractPermits := range map[string][]*auth.Permit{
		"alone":         {sudoPermit()},
		"after another": append(permits("mod.user.see_swarm_action"), sudoPermit()),
	} {
		t.Run(name, func(t *testing.T) {
			steps := &registerSteps{}
			mod := delegatedRegistrar(t, steps, newDelegateNode(&apphost.AppRegisterDecision{
				Allow:           true,
				GrantPermits:    permits("mod.user.see_swarm_action"),
				ContractPermits: contractPermits,
			}))
			w := newRecordingWriter()

			if err := register(t, mod, &apphost.RegisterRequest{}, w); err != nil {
				t.Fatalf("apphost.register rejected before the decision: %v", err)
			}

			if got, want := w.refusal(t), apphost.ErrRegistrationDeclined.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}
			if got := steps.taken(); len(got) != 0 {
				t.Fatalf("a refused registration took steps %q", got)
			}
			if tokens := issuedTokens(t, mod); len(tokens) != 0 {
				t.Fatalf("a refused registration issued %d tokens", len(tokens))
			}
		})
	}
}

// TestRegisterRefusesARelayForContractPermit: a decision whose contract permits
// name mod.nodes.relay_for_action is declined before any write, since the relay
// admission rule refuses a node->app relay-for contract.
func TestRegisterRefusesARelayForContractPermit(t *testing.T) {
	relayFor := nodes.RelayForAction{}.ObjectType()
	for name, contractPermits := range map[string][]*auth.Permit{
		"alone":         permits(relayFor),
		"after another": permits("mod.user.see_swarm_action", relayFor),
	} {
		t.Run(name, func(t *testing.T) {
			steps := &registerSteps{}
			mod := delegatedRegistrar(t, steps, newDelegateNode(&apphost.AppRegisterDecision{
				Allow:           true,
				GrantPermits:    permits("mod.user.see_swarm_action"),
				ContractPermits: contractPermits,
			}))
			w := newRecordingWriter()

			if err := register(t, mod, &apphost.RegisterRequest{}, w); err != nil {
				t.Fatalf("apphost.register rejected before the decision: %v", err)
			}

			if got, want := w.refusal(t), apphost.ErrRegistrationDeclined.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}
			if got := steps.taken(); len(got) != 0 {
				t.Fatalf("a refused registration took steps %q", got)
			}
		})
	}
}

// TestRegisterRefusesASudoGrantPermit: the node signs the grant permits of a
// decision into the node->app contract too, so a decision whose grant permits
// name mod.auth.sudo_action is declined before any write.
func TestRegisterRefusesASudoGrantPermit(t *testing.T) {
	steps := &registerSteps{}
	mod := delegatedRegistrar(t, steps, newDelegateNode(&apphost.AppRegisterDecision{
		Allow:        true,
		GrantPermits: []*auth.Permit{sudoPermit()},
	}))
	w := newRecordingWriter()

	if err := register(t, mod, &apphost.RegisterRequest{}, w); err != nil {
		t.Fatalf("apphost.register rejected before the decision: %v", err)
	}
	if got, want := w.refusal(t), apphost.ErrRegistrationDeclined.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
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

// TestRegisterUnderAcceptAllRefusesASudoContractPermit: accept_all copies the
// asked-for contract permits into its decision, so an app asking for
// mod.auth.sudo_action as a contract permit is declined.
func TestRegisterUnderAcceptAllRefusesASudoContractPermit(t *testing.T) {
	steps := &registerSteps{}
	mod := serveAppsRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}
	w := newRecordingWriter()

	req := &apphost.RegisterRequest{ContractPermits: []*auth.Permit{sudoPermit()}}
	if err := register(t, mod, req, w); err != nil {
		t.Fatalf("apphost.register rejected before the decision: %v", err)
	}

	if got, want := w.refusal(t), apphost.ErrRegistrationDeclined.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if got := steps.taken(); len(got) != 0 {
		t.Fatalf("a refused registration took steps %q", got)
	}
	if tokens := issuedTokens(t, mod); len(tokens) != 0 {
		t.Fatalf("a refused registration issued %d tokens", len(tokens))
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

// opRegisterInput is the requester's side of an apphost.register channel: it
// answers the bytes it holds, then EOF, counts every read, and discards writes.
type opRegisterInput struct {
	in    *bytes.Reader
	reads atomic.Uint64
}

func (r *opRegisterInput) Read(p []byte) (int, error) {
	r.reads.Add(1)
	return r.in.Read(p)
}

func (r *opRegisterInput) Write(p []byte) (int, error) { return len(p), nil }

// opRegisterInputOf answers req and then EOF. A nil req answers EOF at once.
func opRegisterInputOf(t *testing.T, req *apphost.RegisterRequest) *opRegisterInput {
	t.Helper()

	var buf bytes.Buffer
	if req != nil {
		if err := channel.NewSender(&buf).Send(req); err != nil {
			t.Fatalf("encode register_request: %v", err)
		}
	}
	return &opRegisterInput{in: bytes.NewReader(buf.Bytes())}
}

// TestReceiveRegisterRequestRefusesARemovedArgument: a query naming an argument
// apphost.register no longer takes is refused before the request is read.
func TestReceiveRegisterRequestRefusesARemovedArgument(t *testing.T) {
	for _, name := range []string{"name", "grant_permits", "contract_permits"} {
		t.Run(name, func(t *testing.T) {
			input := opRegisterInputOf(t, &apphost.RegisterRequest{})

			req, err := receiveRegisterRequest(channel.New(input), "apphost.register?"+name+"=x")

			if !errors.Is(err, query.ErrUnknownArgument) {
				t.Fatalf("answered (%v, %v); want an error wrapping %v", req, err, query.ErrUnknownArgument)
			}
			if !strings.HasSuffix(err.Error(), ": "+name) {
				t.Fatalf("answered %q; want it to name %q", err, name)
			}
			if n := input.reads.Load(); n != 0 {
				t.Fatalf("read the channel %d times; want none", n)
			}
		})
	}
}

// TestReceiveRegisterRequestFailsOnEarlyEOF: a requester that closes before
// sending its request ends the read with io.ErrUnexpectedEOF.
func TestReceiveRegisterRequestFailsOnEarlyEOF(t *testing.T) {
	req, err := receiveRegisterRequest(channel.New(opRegisterInputOf(t, nil)), "apphost.register")

	if !errors.Is(err, io.ErrUnexpectedEOF) || req != nil {
		t.Fatalf("answered (%v, %v); want (nil, %v)", req, err, io.ErrUnexpectedEOF)
	}
}

// TestReceiveRegisterRequestRefusesAnInvalidPermit: a permit naming no action,
// in either list, refuses the request with auth.ErrInvalidPermit.
func TestReceiveRegisterRequestRefusesAnInvalidPermit(t *testing.T) {
	actionless := []*auth.Permit{{Action: ""}}
	for name, req := range map[string]*apphost.RegisterRequest{
		"grant permit":    {GrantPermits: actionless},
		"contract permit": {ContractPermits: actionless},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := receiveRegisterRequest(channel.New(opRegisterInputOf(t, req)), "apphost.register")

			if !errors.Is(err, auth.ErrInvalidPermit) || got != nil {
				t.Fatalf("answered (%v, %v); want (nil, an error wrapping %v)", got, err, auth.ErrInvalidPermit)
			}
		})
	}
}

// opRegisterModule is a registrar whose auth, crypto and objects writes record
// into steps and refuse as steps says.
func opRegisterModule(t *testing.T, steps *registerSteps) *Module {
	t.Helper()

	mod := serveAppsRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}
	return mod
}

// TestRegisterRefusesARemovedArgument: apphost.register answers a query naming
// a removed argument with an error naming it, without waiting for input, and
// mints no identity.
func TestRegisterRefusesARemovedArgument(t *testing.T) {
	steps := &registerSteps{}
	mod := opRegisterModule(t, steps)
	w := newRecordingWriter()

	if err := route(t, mod.OpRegister, astral.GenerateIdentity(), "apphost.register?name=x", w); err != nil {
		t.Fatalf("apphost.register rejected before reading the query: %v", err)
	}

	want := query.ErrUnknownArgument.Error() + ": name"
	if got := w.refusal(t); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if got := steps.taken(); len(got) != 0 {
		t.Fatalf("a refused registration took steps %q", got)
	}
	if tokens := issuedTokens(t, mod); len(tokens) != 0 {
		t.Fatalf("a refused registration issued %d tokens", len(tokens))
	}
}

// TestRegisterRefusesANetworkOrigin: a query that arrived over a link is
// refused before the request is read, since an identity minted for it is
// indistinguishable from a local app.
func TestRegisterRefusesANetworkOrigin(t *testing.T) {
	steps := &registerSteps{}
	mod := opRegisterModule(t, steps)
	w := newRecordingWriter()

	if err := routeServeAppsFromNetwork(t, mod.OpRegister, astral.GenerateIdentity(), "apphost.register", w); err != nil {
		t.Fatalf("apphost.register rejected before answering: %v", err)
	}

	if got, want := w.refusal(t), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if got := steps.taken(); len(got) != 0 {
		t.Fatalf("a refused registration took steps %q", got)
	}
	if tokens := issuedTokens(t, mod); len(tokens) != 0 {
		t.Fatalf("a refused registration issued %d tokens", len(tokens))
	}
}

// TestRegisterStoreAppContractStoresTheSignedContract: with every write
// accepted, the relay contract from the new key to the node is indexed, the key
// is stored and indexed, and the signed contract is stored last.
func TestRegisterStoreAppContractStoresTheSignedContract(t *testing.T) {
	steps := &registerSteps{}
	mod := opRegisterModule(t, steps)
	key := secp256k1.New()
	guestID := secp256k1.Identity(secp256k1.PublicKey(key))

	signed, err := mod.storeAppContract(astral.NewContext(nil), key, guestID)
	if err != nil {
		t.Fatalf("storeAppContract: %v", err)
	}

	if !signed.Issuer.IsEqual(guestID) || !signed.Subject.IsEqual(mod.node.Identity()) {
		t.Fatalf("signed a contract from %v to %v; want from %v to %v", signed.Issuer, signed.Subject, guestID, mod.node.Identity())
	}
	if err := secp256k1sig.VerifyASN1(secp256k1.PublicKey(key), signed.Contract.SignableHash(), signed.IssuerSig); err != nil {
		t.Fatalf("the issuer signature does not verify against the new key: %v", err)
	}
	if want := []string{stepIndexRelay, stepStoreKey, stepIndexKey}; !slices.Equal(steps.taken(), want) {
		t.Fatalf("storeAppContract took steps %q; want %q", steps.taken(), want)
	}
	if stored := steps.storedRelays(); len(stored) != 1 || stored[0] != signed {
		t.Fatalf("stored relay contracts %v; want only the one returned", stored)
	}
}

// TestRegisterStoreAppContractStopsAtTheFirstFailure: a write that fails ends
// storeAppContract with its error, and no later write runs: the signed relay
// contract is stored only after the key is stored and indexed.
func TestRegisterStoreAppContractStopsAtTheFirstFailure(t *testing.T) {
	refused := errors.New("write refused")
	for _, tc := range []struct {
		name  string
		steps *registerSteps
		want  []string
	}{
		{"sign subject", &registerSteps{signErr: refused}, nil},
		{"store key", &registerSteps{storeKeyErr: refused}, []string{stepIndexRelay}},
		{"index key", &registerSteps{indexKeyErr: refused}, []string{stepIndexRelay, stepStoreKey}},
		{"store relay contract", &registerSteps{storeRelayErr: refused}, []string{stepIndexRelay, stepStoreKey, stepIndexKey}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mod := opRegisterModule(t, tc.steps)
			key := secp256k1.New()

			signed, err := mod.storeAppContract(astral.NewContext(nil), key, secp256k1.Identity(secp256k1.PublicKey(key)))

			if !errors.Is(err, refused) || signed != nil {
				t.Fatalf("answered (%v, %v); want (nil, %v)", signed, err, refused)
			}
			if got := tc.steps.taken(); !slices.Equal(got, tc.want) {
				t.Fatalf("storeAppContract took steps %q; want %q", got, tc.want)
			}
			if stored := tc.steps.storedRelays(); len(stored) != 0 {
				t.Fatalf("stored %d relay contracts; want none", len(stored))
			}
		})
	}
}

// TestRegisterStoreAppContractRefusesAKeyThatCannotSign: a key that cannot
// sign the relay contract as its issuer ends storeAppContract with
// cryptomod.ErrUnsupportedKeyType before any write.
func TestRegisterStoreAppContractRefusesAKeyThatCannotSign(t *testing.T) {
	steps := &registerSteps{}
	mod := opRegisterModule(t, steps)

	signed, err := mod.storeAppContract(astral.NewContext(nil), &crypto.PrivateKey{Type: "ed25519"}, astral.GenerateIdentity())

	if !errors.Is(err, cryptomod.ErrUnsupportedKeyType) || signed != nil {
		t.Fatalf("answered (%v, %v); want (nil, %v)", signed, err, cryptomod.ErrUnsupportedKeyType)
	}
	if got := steps.taken(); len(got) != 0 {
		t.Fatalf("storeAppContract took steps %q; want none", got)
	}
	if stored := steps.storedRelays(); len(stored) != 0 {
		t.Fatalf("stored %d relay contracts; want none", len(stored))
	}
}
