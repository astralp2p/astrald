package apphost

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/policy"
	"github.com/astralp2p/astral-go/astral"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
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

// registerSteps records, in order, the steps apphost.register takes and the
// authorizer assignments it records. It refuses to index a relay contract when
// indexErr is set, and refuses an assignment when setErr is set.
type registerSteps struct {
	mu       sync.Mutex
	steps    []string
	assigned []*auth.AuthorizerAssignment
	indexErr error
	setErr   error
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

	token, err := mod.provisionApp(astral.NewContext(nil), &apphost.AppRegisterDecision{Allow: true})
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

// delegatedRegistrar is a registrar whose registration policy is delegated to
// node, which answers one question.
func delegatedRegistrar(t *testing.T, steps *registerSteps, node *delegateNode) *Module {
	t.Helper()

	mod := serveAppsRegistrar(t)
	mod.node = node
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}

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
