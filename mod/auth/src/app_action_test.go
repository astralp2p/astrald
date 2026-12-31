package auth

import (
	"errors"
	"fmt"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// registerAction registers an action type at runtime, as an app does, with a field Page of its own.
func registerAction(t *testing.T, name string) {
	t.Helper()

	registerType(t, name,
		astral.Field{Name: "Check", Spec: &astral.RefSpec{Type: "mod.auth.check"}},
		astral.Field{Name: "Page", Spec: &astral.PrimitiveSpec{PrimitiveType: "string8"}},
	)
}

func registerType(t *testing.T, name string, fields ...astral.Field) {
	t.Helper()

	if _, err := astral.Register(astral.NewBlueprint(name, fields...)); err != nil {
		t.Fatalf("register %v: %v", name, err)
	}
}

func appAction(t *testing.T, name string, actor *astral.Identity) *astral.RuntimeObject {
	t.Helper()

	o, ok := astral.New(name).(*astral.RuntimeObject)
	if !ok {
		t.Fatalf("%v is not registered at runtime", name)
	}
	holder, ok := authapi.ActorOf(o)
	if !ok {
		t.Fatalf("%v is not an action", name)
	}
	holder.SetActor(actor)
	if err := o.Set("Page", "home"); err != nil {
		t.Fatal(err)
	}
	return o
}

func bundle(t *testing.T, objects ...astral.Object) *astral.Bundle {
	t.Helper()

	b := astral.NewBundle()
	if err := b.Append(objects...); err != nil {
		t.Fatal(err)
	}
	return b
}

// TestAnAppsOwnActionIsLent: the authority allows node an action of a type registered at runtime, and node lends it by
// contract. The authority receives the app's own field, and the issuer as the actor.
func TestAnAppsOwnActionIsLent(t *testing.T) {
	const typ = "test.app.lent_action"
	registerAction(t, typ)
	mod := admitModule(t)
	node, client := astral.GenerateIdentity(), astral.GenerateIdentity()
	stub := &stubAsk{allow: map[string]bool{node.String(): true}}
	mod.AddExternalAuthorizer(typ, nil, ExternalConfig{}, stub)
	ctx := astral.NewContext(nil)

	if mod.Authorize(ctx, appAction(t, typ, client)) {
		t.Fatal("allowed without a contract")
	}
	indexAll(t, mod, indexed{node, client, time.Hour, &authapi.Clause{Type: typ}})
	stub.questions = nil
	if !mod.Authorize(ctx, appAction(t, typ, client)) {
		t.Fatal("refused with a contract from node")
	}
	asked := stub.questions[0].(*astral.RuntimeObject)
	if page := asked.Get("Page").(*astral.String8); *page != "home" {
		t.Fatalf("the authority received Page %q", *page)
	}

	stub.allow = nil
	if mod.Authorize(ctx, appAction(t, typ, client)) {
		t.Fatal("allowed though the authority refuses node")
	}
}

func TestAuthorizeRefusesAnObjectThatIsNoAction(t *testing.T) {
	registerType(t, "test.app.object", astral.Field{Name: "Page", Spec: &astral.PrimitiveSpec{PrimitiveType: "string8"}})
	mod := testModule(t)
	stub := &stubAsk{answer: true}
	actor := astral.GenerateIdentity()
	check := authapi.NewCheck(actor)

	for _, o := range []astral.Object{astral.New("test.app.object"), &check, &authapi.RoleCheck{Check: check}, astral.NewString8("x"), nil} {
		if o != nil {
			mod.AddExternalAuthorizer(o.ObjectType(), nil, ExternalConfig{}, stub)
		}
		if mod.Authorize(astral.NewContext(nil), o) {
			t.Errorf("%T was authorized", o)
		}
	}
}

// TestAContractWaitsForItsType: a contract that arrives before the app registered the clause's type, or a constraint's,
// is indexed and grants nothing, and counts once the type is registered.
func TestAContractWaitsForItsType(t *testing.T) {
	const limit = "test.app.late_limit"
	registerAction(t, "test.app.early_action")

	for name, c := range map[string]struct {
		clause   *authapi.Clause
		register func()
	}{
		"the clause's type": {
			&authapi.Clause{Type: "test.app.late_action"},
			func() { registerAction(t, "test.app.late_action") },
		},
		"a constraint's type": {
			&authapi.Clause{Type: "test.app.early_action", Constraints: bundle(t, astral.NewUnparsedObject(limit, []byte{4, 'h', 'o', 'm', 'e'}))},
			func() {
				registerType(t, limit, astral.Field{Name: "Page", Spec: &astral.PrimitiveSpec{PrimitiveType: "string8"}})
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			mod := admitModule(t)
			ctx := astral.NewContext(nil)
			node, client := astral.GenerateIdentity(), astral.GenerateIdentity()
			mod.AddExternalAuthorizer(string(c.clause.Type), nil, ExternalConfig{}, &stubAsk{allow: map[string]bool{node.String(): true}})
			indexAll(t, mod, indexed{node, client, time.Hour, c.clause})

			if found, err := mod.SignedContracts().WithSubject(client).Find(ctx); err != nil || len(found) != 0 {
				t.Fatalf("the contract counts before its type is known: %v, %v", found, err)
			}
			c.register()
			if !mod.Authorize(ctx, appAction(t, string(c.clause.Type), client)) {
				t.Fatal("refused once the type is registered")
			}
		})
	}
}

// TestAWaitingContractHidesNoFault: a clause that no later registration makes valid still refuses the contract.
func TestAWaitingContractHidesNoFault(t *testing.T) {
	mod := admitModule(t)
	sc := signedContract(astral.GenerateIdentity(), astral.GenerateIdentity(), time.Hour,
		&authapi.Clause{Type: "test.app.never_registered"}, role("test.role", 1))

	err := mod.IndexContract(astral.NewContext(nil), sc)
	if !errors.Is(err, authapi.ErrInvalidContract) || errors.Is(err, authapi.ErrUnknownType) {
		t.Fatalf("IndexContract: %v; want the delegable role refused", err)
	}
	if mod.db.contractExists(objectIDOf(t, sc)) {
		t.Fatal("a refused contract was stored")
	}
}

// judge allows root the question it gets when accept takes the constraints.
type judge struct {
	root   *astral.Identity
	accept func([]*astral.Bundle) bool
	asked  int
}

func (*judge) String() string { return "stub://judge" }

func (j *judge) Ask(_ *astral.Context, question astral.Object) (bool, error) {
	q, ok := question.(*authapi.ConstrainedAction)
	if !ok {
		return false, nil
	}
	holder, _ := authapi.ActorOf(q.Action)
	if !holder.Actor().IsEqual(j.root) {
		return false, nil
	}
	j.asked++
	return j.accept(q.Constraints), nil
}

// TestTheAuthorityJudgesTheConstraintsOfAnAppsAction: the authority receives the constraints of every contract on the
// way, the clause nearest the caller first, and its answer decides.
func TestTheAuthorityJudgesTheConstraintsOfAnAppsAction(t *testing.T) {
	const typ = "test.app.limited_action"
	registerAction(t, typ)
	ctx := astral.NewContext(nil)
	root, mid, client := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	limited := func(delegation uint8, limit string) *authapi.Clause {
		return &authapi.Clause{Type: typ, Delegation: astral.Uint8(delegation), Constraints: bundle(t, astral.NewString8(limit))}
	}

	mod := admitModule(t)
	indexAll(t, mod, indexed{root, mid, time.Hour, limited(1, "outer")}, indexed{mid, client, time.Hour, limited(0, "inner")})
	if mod.Authorize(ctx, appAction(t, typ, client)) {
		t.Fatal("allowed with no authority to judge the constraints")
	}

	var got []string
	j := &judge{root: root, accept: func(cs []*astral.Bundle) bool {
		got = nil
		for _, b := range cs {
			got = append(got, string(*b.Objects()[0].(*astral.String8)))
		}
		return true
	}}
	mod.AddExternalAuthorizer(typ, nil, ExternalConfig{}, j)
	if !mod.Authorize(ctx, appAction(t, typ, client)) {
		t.Fatal("refused though the authority accepts the constraints")
	}
	if len(got) != 2 || got[0] != "inner" || got[1] != "outer" {
		t.Fatalf("the authority received %v; want inner, outer", got)
	}

	j.accept = func([]*astral.Bundle) bool { return false }
	if mod.Authorize(ctx, appAction(t, typ, client)) {
		t.Fatal("allowed though the authority refuses the constraints")
	}
	if j.asked != 2 {
		t.Fatalf("the authority judged %d questions; want 2", j.asked)
	}
}

// TestOneIssuerUnderTwoConstraintsIsTwoQuestions: a refusal under one contract's constraints does not answer for the
// constraints of another.
func TestOneIssuerUnderTwoConstraintsIsTwoQuestions(t *testing.T) {
	const typ = "test.app.two_ways_action"
	registerAction(t, typ)
	mod := admitModule(t)
	root, client := astral.GenerateIdentity(), astral.GenerateIdentity()
	for _, limit := range []string{"wrong", "right"} {
		indexAll(t, mod, indexed{root, client, time.Hour, &authapi.Clause{Type: typ, Constraints: bundle(t, astral.NewString8(limit))}})
	}
	mod.AddExternalAuthorizer(typ, nil, ExternalConfig{}, &judge{root: root, accept: func(cs []*astral.Bundle) bool {
		return *cs[0].Objects()[0].(*astral.String8) == "right"
	}})

	if !mod.Authorize(astral.NewContext(nil), appAction(t, typ, client)) {
		t.Fatal("the contract the authority accepts was not tried")
	}
}

// TestAWalkAsksABoundedNumberOfQuestions: contracts with different constraints make different questions about one
// issuer. The walk stops asking about issuers at the bound, and still asks about the caller.
func TestAWalkAsksABoundedNumberOfQuestions(t *testing.T) {
	const typ = "test.app.many_ways_action"
	registerAction(t, typ)
	mod := admitModule(t)
	root, client := astral.GenerateIdentity(), astral.GenerateIdentity()
	for i := range maxIssuerQuestions + 5 {
		indexAll(t, mod, indexed{root, client, time.Hour, &authapi.Clause{Type: astral.String8(typ), Constraints: bundle(t, astral.NewString8(fmt.Sprint(i)))}})
	}
	stub := &stubAsk{allow: map[string]bool{client.String(): true}}
	mod.AddExternalAuthorizer(typ, nil, ExternalConfig{}, stub)

	if !mod.Authorize(astral.NewContext(nil), appAction(t, typ, client)) {
		t.Fatal("the caller itself was not asked about")
	}
	if n := stub.timesAskedAbout(root); n != maxIssuerQuestions {
		t.Fatalf("asked %d questions about the issuer; want %d", n, maxIssuerQuestions)
	}
}
