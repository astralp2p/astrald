package auth

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func relayPermit() *auth.Permit {
	return &auth.Permit{Action: astral.String8(nodes.RelayForAction{}.ObjectType())}
}

// relayAccepted asks what a node asks when a peer relays a query for forID
// (mod/nodes/src/mux.go handleRelayQuery).
func relayAccepted(mod *Module, relayer, forID *astral.Identity) bool {
	return mod.Authorize(astral.NewContext(nil), &nodes.RelayForAction{
		Action: auth.NewAction(relayer),
		ForID:  forID,
	})
}

// TestWithdrawRelayContractStopsRelayedQueries: an app's and a mailbox's relay
// contract each admit a relayed query until the operator withdraws it; the
// withdrawal refuses the identity it names and no other, and indexing the
// contract again does not bring it back.
func TestWithdrawRelayContractStopsRelayedQueries(t *testing.T) {
	mod := testModule(t)
	// why: the nodes module's own rule, which a contract delegates to: an actor
	// relays for its own identity.
	mod.Add(authmod.Func[*nodes.RelayForAction](func(_ *astral.Context, a *nodes.RelayForAction) bool {
		return a.Actor().IsEqual(a.ForID)
	}))

	host := astral.GenerateIdentity()
	app, mailbox, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	appContract := signedContract(app, host, time.Hour, relayPermit())
	for _, who := range []*astral.Identity{app, mailbox, other} {
		sc := appContract
		if who != app {
			sc = signedContract(who, host, time.Hour, relayPermit())
		}
		storeContract(t, mod, sc)
		if !relayAccepted(mod, host, who) {
			t.Fatalf("before the withdrawal the host cannot relay for %v", who)
		}
	}

	for _, who := range []*astral.Identity{app, mailbox} {
		n, err := mod.WithdrawContracts(who, &nodes.RelayForAction{})
		if err != nil || n != 1 {
			t.Fatalf("WithdrawContracts(%v) = %v, %v; want 1, nil", who, n, err)
		}
		if relayAccepted(mod, host, who) {
			t.Errorf("after the withdrawal the host still relays for %v", who)
		}
	}

	if !relayAccepted(mod, host, other) {
		t.Error("withdrawing two identities refused a third")
	}

	// the indexer and a sibling's push index the same object again
	if err := mod.IndexContract(astral.NewContext(nil), appContract); err != nil {
		t.Fatalf("index again: %v", err)
	}
	if relayAccepted(mod, host, app) {
		t.Error("indexing the contract again revived it")
	}

	n, err := mod.WithdrawContracts(app, &nodes.RelayForAction{})
	if err != nil || n != 0 {
		t.Errorf("second WithdrawContracts = %v, %v; want 0, nil", n, err)
	}
}

// TestWithdrawContractsTouchesOnlyTheAction: a contract of the issuer that holds
// no permit for the action stays.
func TestWithdrawContractsTouchesOnlyTheAction(t *testing.T) {
	mod := testModule(t)
	issuer, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	storeContract(t, mod, signedContract(issuer, subject, time.Hour, permit(0)))

	n, err := mod.WithdrawContracts(issuer, &nodes.RelayForAction{})
	if err != nil || n != 0 {
		t.Fatalf("WithdrawContracts = %v, %v; want 0, nil", n, err)
	}

	found, err := mod.SignedContracts().WithIssuer(issuer).Find(astral.NewContext(nil))
	if err != nil || len(found) != 1 {
		t.Fatalf("contracts of the issuer = %v, %v; want the one test.action contract", len(found), err)
	}
}

// TestWithdrawContractsRunsOnContractWithdrawn: a withdrawal that takes back a
// contract runs every OnContractWithdrawn callback once with the issuer, after
// the contract stopped authorizing; one that takes back nothing runs none.
func TestWithdrawContractsRunsOnContractWithdrawn(t *testing.T) {
	mod := testModule(t)
	mod.Add(authmod.Func[*nodes.RelayForAction](func(_ *astral.Context, a *nodes.RelayForAction) bool {
		return a.Actor().IsEqual(a.ForID)
	}))
	host, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	storeContract(t, mod, signedContract(app, host, time.Hour, relayPermit()))

	var issuers []*astral.Identity
	var acceptedInCallback []bool
	mod.OnContractWithdrawn(func(issuer *astral.Identity) {
		issuers = append(issuers, issuer)
		acceptedInCallback = append(acceptedInCallback, relayAccepted(mod, host, app))
	})

	if n, err := mod.WithdrawContracts(app, &nodes.RelayForAction{}); err != nil || n != 1 {
		t.Fatalf("WithdrawContracts = %v, %v; want 1, nil", n, err)
	}
	if len(issuers) != 1 || !issuers[0].IsEqual(app) {
		t.Fatalf("callbacks ran with %v; want once with the issuer %v", issuers, app)
	}
	if acceptedInCallback[0] {
		t.Fatal("the callback ran while the contract still authorized")
	}

	if n, err := mod.WithdrawContracts(app, &nodes.RelayForAction{}); err != nil || n != 0 {
		t.Fatalf("second WithdrawContracts = %v, %v; want 0, nil", n, err)
	}
	if len(issuers) != 1 {
		t.Fatalf("a withdrawal that took back nothing ran a callback")
	}
}

// TestWithdrawContractsToTakesOnlySubject: a withdrawal by subject takes back
// the subject's contracts for the action and no other: not one the subject
// issued, not one to another subject of the same issuer, and not one of the
// subject for another action. It runs the callbacks once with the subject.
func TestWithdrawContractsToTakesOnlySubject(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	host, app, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	otherAction := &auth.Permit{Action: "test.other_action"}
	storeContract(t, mod, signedContract(host, app, time.Hour, permit(0)))
	kept := []*auth.SignedContract{
		signedContract(host, other, time.Hour, permit(0)),
		signedContract(app, host, time.Hour, permit(0)),
		signedContract(host, app, time.Hour, otherAction),
	}
	for _, sc := range kept {
		storeContract(t, mod, sc)
	}
	var named []*astral.Identity
	mod.OnContractWithdrawn(func(id *astral.Identity) { named = append(named, id) })

	n, err := mod.WithdrawContractsTo(app, &testAction{})
	if err != nil || n != 1 {
		t.Fatalf("WithdrawContractsTo = %v, %v; want 1, nil", n, err)
	}
	if len(named) != 1 || !named[0].IsEqual(app) {
		t.Fatalf("callbacks ran with %v; want once with the subject %v", named, app)
	}

	found, err := mod.SignedContracts().WithSubject(app).Find(ctx)
	if err != nil || len(found) != 1 || len(found[0].HasPermit("test.other_action")) == 0 {
		t.Fatalf("active contracts to the subject = %v, %v; want only the test.other_action one", len(found), err)
	}
	for _, sc := range kept[:2] {
		got, err := mod.SignedContracts().WithIssuer(sc.Issuer).WithSubject(sc.Subject).Find(ctx)
		if err != nil || len(got) != 1 {
			t.Errorf("active contracts %v -> %v = %v, %v; want 1", sc.Issuer, sc.Subject, len(got), err)
		}
	}

	if n, err := mod.WithdrawContractsTo(app, &testAction{}); err != nil || n != 0 {
		t.Fatalf("second WithdrawContractsTo = %v, %v; want 0, nil", n, err)
	}
	if _, err := mod.WithdrawContractsTo(nil, &testAction{}); err == nil {
		t.Fatal("WithdrawContractsTo without a subject succeeded")
	}
}
