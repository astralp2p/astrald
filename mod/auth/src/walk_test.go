package auth

import (
	"io"
	"slices"
	"testing"
	"time"

	authmod "github.com/astralp2p/astrald/mod/auth"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	shellapi "github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	"gorm.io/gorm"
)

// testAction is an action whose constraints pass only when absent.
type testAction struct {
	authapi.Check
}

// astral:blueprint-ignore
func (testAction) ObjectType() string { return "test.action" }

// testRootRole is a role marked ChainRoot, so its ByRole rows answer for an issuer.
type testRootRole struct {
	authapi.RoleCheck
}

// astral:blueprint-ignore
func (testRootRole) ObjectType() string { return "test.root_role" }

func (testRootRole) ChainRoot() {}

func (r testRootRole) WriteTo(w io.Writer) (int64, error) { return astral.Objectify(&r).WriteTo(w) }

func (r *testRootRole) ReadFrom(rd io.Reader) (int64, error) { return astral.Objectify(r).ReadFrom(rd) }

// testRole is a role without the marker.
type testRole struct {
	authapi.RoleCheck
}

// astral:blueprint-ignore
func (testRole) ObjectType() string { return "test.role" }

func (r testRole) WriteTo(w io.Writer) (int64, error) { return astral.Objectify(&r).WriteTo(w) }

func (r *testRole) ReadFrom(rd io.Reader) (int64, error) { return astral.Objectify(r).ReadFrom(rd) }

func init() {
	astral.MustAdd(&testAction{})
	astral.MustAdd(&testRootRole{})
	astral.MustAdd(&testRole{})
}

func (a testAction) WriteTo(w io.Writer) (int64, error) {
	return astral.Objectify(&a).WriteTo(w)
}

func (a *testAction) ReadFrom(r io.Reader) (int64, error) {
	return astral.Objectify(a).ReadFrom(r)
}

func (a testAction) ApplyConstraints(cs *astral.Bundle) bool {
	return cs == nil || len(cs.Objects()) == 0
}

func testModule(t *testing.T) *Module {
	t.Helper()

	gdb, err := gorm.Open(assets.SQLiteDialector(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	db := &DB{gdb}
	if err := db.AutoMigrate(&dbContract{}, &dbContractClause{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	return &Module{db: db, log: log.New(astral.GenerateIdentity())}
}

// allowRoot gives root testRootRole, which backs testAction down a chain.
func allowRoot(mod *Module, root *astral.Identity) {
	mod.Add(
		authmod.Func[*testRootRole](func(_ *astral.Context, r *testRootRole) bool { return r.Actor().IsEqual(root) }),
		authmod.ByRole[*testRootRole, *testAction](),
	)
}

func dummySig() *crypto.Signature {
	return &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16("dummy")}
}

// seedContract stores an issuer→subject contract carrying the given clauses.
func seedContract(t *testing.T, mod *Module, issuer, subject *astral.Identity, clauses ...*authapi.Clause) {
	t.Helper()

	sc := &authapi.SignedContract{
		Contract: &authapi.Contract{
			Issuer:    issuer,
			Subject:   subject,
			Clauses:   clauses,
			ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
		},
		IssuerSig:  dummySig(),
		SubjectSig: dummySig(),
	}

	if err := mod.db.storeSignedContract(sc); err != nil {
		t.Fatalf("store contract: %v", err)
	}
}

func testClause(delegation uint8) *authapi.Clause {
	return &authapi.Clause{Type: "test.action", Delegation: astral.Uint8(delegation)}
}

func constrainedClause(delegation uint8) *authapi.Clause {
	cs := astral.NewBundle()
	if err := cs.Append(&astral.Ack{}); err != nil {
		panic(err)
	}
	return &authapi.Clause{Type: "test.action", Constraints: cs, Delegation: astral.Uint8(delegation)}
}

func action(actor *astral.Identity) *testAction {
	return &testAction{Check: authapi.NewCheck(actor)}
}

func TestAuthorizeDirect(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	root := astral.GenerateIdentity()
	other := astral.GenerateIdentity()
	allowRoot(mod, root)

	if !mod.Authorize(ctx, action(root)) {
		t.Fatal("root: want allow")
	}
	if mod.Authorize(ctx, action(other)) {
		t.Fatal("other: want deny")
	}
}

func TestAuthorizeOneHop(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	root := astral.GenerateIdentity()
	leaf := astral.GenerateIdentity()
	allowRoot(mod, root)

	// a non-delegable clause still authorizes the direct subject
	seedContract(t, mod, root, leaf, testClause(0))

	if !mod.Authorize(ctx, action(leaf)) {
		t.Fatal("leaf: want allow via one-hop contract")
	}
}

func TestAuthorizeTwoHopChain(t *testing.T) {
	ctx := astral.NewContext(nil)
	root := astral.GenerateIdentity()
	mid := astral.GenerateIdentity()
	leaf := astral.GenerateIdentity()

	// root link permits one hop below it: chain resolves
	mod := testModule(t)
	allowRoot(mod, root)
	seedContract(t, mod, root, mid, testClause(1))
	seedContract(t, mod, mid, leaf, testClause(0))
	if !mod.Authorize(ctx, action(leaf)) {
		t.Fatal("leaf: want allow via two-hop chain")
	}
	if !mod.Authorize(ctx, action(mid)) {
		t.Fatal("mid: want allow via one-hop chain")
	}

	// root link non-delegable: mid still passes, leaf does not
	mod = testModule(t)
	allowRoot(mod, root)
	seedContract(t, mod, root, mid, testClause(0))
	seedContract(t, mod, mid, leaf, testClause(0))
	if mod.Authorize(ctx, action(leaf)) {
		t.Fatal("leaf: want deny - root link is non-delegable")
	}
	if !mod.Authorize(ctx, action(mid)) {
		t.Fatal("mid: want allow - direct subject of the root link")
	}
}

func TestAuthorizeInflatedMiddle(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	root := astral.GenerateIdentity()
	mid := astral.GenerateIdentity()
	leaf := astral.GenerateIdentity()
	allowRoot(mod, root)

	// the middle link overpromises; the root link's 0 caps the chain
	seedContract(t, mod, root, mid, testClause(0))
	seedContract(t, mod, mid, leaf, testClause(255))

	if mod.Authorize(ctx, action(leaf)) {
		t.Fatal("leaf: want deny - intermediary cannot inflate delegation")
	}
}

func TestAuthorizeConstraintOnRootLink(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	root := astral.GenerateIdentity()
	mid := astral.GenerateIdentity()
	leaf := astral.GenerateIdentity()
	allowRoot(mod, root)

	// constraints apply at every link: the root link's constraints fail the
	// action even though the leaf link is unconstrained
	seedContract(t, mod, root, mid, constrainedClause(1))
	seedContract(t, mod, mid, leaf, testClause(0))

	if mod.Authorize(ctx, action(leaf)) {
		t.Fatal("leaf: want deny - root link constraints must apply")
	}
}

func TestAuthorizeCycle(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	a := astral.GenerateIdentity()
	b := astral.GenerateIdentity()
	allowRoot(mod, astral.GenerateIdentity()) // root unreachable from the cycle

	seedContract(t, mod, a, b, testClause(255))
	seedContract(t, mod, b, a, testClause(255))

	if mod.Authorize(ctx, action(a)) {
		t.Fatal("a: want deny - cyclic contracts grant nothing")
	}
}

// TestAuthorizeIssuerStartsAtIssuerLevel: AuthorizeIssuer asks the walk one
// chain link above the caller. A handler answers there, a contract passes its
// subject on only when its clause is delegable one link further, and a veto
// refuses the identity it names.
func TestAuthorizeIssuerStartsAtIssuerLevel(t *testing.T) {
	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		name   string
		vetoed bool
		issuer bool
	}{
		{"handler", false, true},
		{"vetoed handler", true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			mod := testModule(t)
			root := astral.GenerateIdentity()
			allowRoot(mod, root)
			if c.vetoed {
				vetoing(mod, root)
			}
			if got := mod.AuthorizeIssuer(ctx, action(root)); got != c.issuer {
				t.Fatalf("AuthorizeIssuer(root) = %v; want %v", got, c.issuer)
			}
		})
	}

	mod := testModule(t)
	root, holder, delegate := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	allowRoot(mod, root)
	seedContract(t, mod, root, holder, testClause(0))
	seedContract(t, mod, root, delegate, testClause(1))
	if mod.AuthorizeIssuer(ctx, action(holder)) {
		t.Error("holder: want deny - its permit is not delegable, so it issues nothing")
	}
	if !mod.Authorize(ctx, action(holder)) {
		t.Error("holder: want allow as the caller")
	}
	if !mod.AuthorizeIssuer(ctx, action(delegate)) {
		t.Error("delegate: want allow - its permit is delegable one hop")
	}
}

func TestAuthorizeActorRestored(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	root := astral.GenerateIdentity()
	mid := astral.GenerateIdentity()
	leaf := astral.GenerateIdentity()
	allowRoot(mod, root)
	seedContract(t, mod, root, mid, testClause(1))
	seedContract(t, mod, mid, leaf, testClause(0))

	allowed := action(leaf)
	if !mod.Authorize(ctx, allowed) {
		t.Fatal("leaf: want allow")
	}
	if !allowed.Actor().IsEqual(leaf) {
		t.Fatal("actor not restored after an allowed walk")
	}

	denied := action(astral.GenerateIdentity())
	if mod.Authorize(ctx, denied) {
		t.Fatal("stranger: want deny")
	}
	if denied.Actor().IsEqual(leaf) || denied.Actor().IsEqual(root) {
		t.Fatal("actor not restored after a denied walk")
	}
}

func sudoAction(actor, as *astral.Identity) *shellapi.SudoAction {
	return &shellapi.SudoAction{Check: authapi.NewCheck(actor), AsID: as}
}

// TestAuthorizeRefusesAnEmptyActor covers an apphost session without a token,
// which names no actor. A handler that allows everyone, a contract made out
// to another identity, and an authority that allows everyone each grant nothing.
func TestAuthorizeRefusesAnEmptyActor(t *testing.T) {
	mod := testModule(t)
	mod.Add(authmod.Func[*shellapi.SudoAction](isSelf))
	mod.Add(authmod.Func[*testAction](func(*astral.Context, *testAction) bool { return true }))
	stub := withAuthority(t, mod)
	stub.answer = true
	ctx := astral.NewContext(nil)

	user := astral.GenerateIdentity()
	wallet := astral.GenerateIdentity()
	seedContract(t, mod, user, wallet, testClause(0))

	for _, empty := range []*astral.Identity{nil, {}} {
		if mod.Authorize(ctx, action(empty)) {
			t.Fatal("allow-all handler: want deny for an empty actor")
		}
		if mod.Authorize(ctx, sudoAction(empty, empty)) {
			t.Fatal("sudo as itself: want deny for an empty actor")
		}
	}
	if len(stub.asked) > 0 {
		t.Fatal("the authority was asked about an empty actor")
	}

	if !mod.Authorize(ctx, action(wallet)) {
		t.Fatal("allow-all handler: want allow for a named actor")
	}
	if !mod.Authorize(ctx, sudoAction(wallet, wallet)) {
		t.Fatal("sudo as itself: want allow for a named actor")
	}
}

// vetoing registers a veto that refuses the named identities and returns the
// set, so a test can lift a refusal and count none.
func vetoing(mod *Module, ids ...*astral.Identity) map[string]bool {
	set := map[string]bool{}
	for _, id := range ids {
		set[id.String()] = true
	}
	mod.AddVeto(func(actor *astral.Identity) bool { return set[actor.String()] })
	return set
}

// TestAuthorizeVetoRefusesTheActor: a vetoed actor holds a handler's allow and a
// contract's clause alike and gets neither; an identity no veto names is
// unaffected.
func TestAuthorizeVetoRefusesTheActor(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	root := astral.GenerateIdentity()
	member := astral.GenerateIdentity()
	other := astral.GenerateIdentity()
	allowRoot(mod, root)
	seedContract(t, mod, root, member, testClause(0))
	seedContract(t, mod, root, other, testClause(0))
	vetoing(mod, member)

	if mod.Authorize(ctx, action(member)) {
		t.Fatal("member: want deny - the contract permits it but the veto names it")
	}
	if !mod.Authorize(ctx, action(other)) {
		t.Fatal("other: want allow - no veto names it")
	}
	if !mod.Authorize(ctx, action(root)) {
		t.Fatal("root: want allow - no veto names it")
	}

	// a handler's allow is no more a defence than a contract's
	mod = testModule(t)
	allowRoot(mod, root)
	vetoing(mod, root)
	if mod.Authorize(ctx, action(root)) {
		t.Fatal("root: want deny - a handler allows it but the veto names it")
	}
}

// TestAuthorizeVetoRefusesAManagementSubject is the expelled management node:
// the subject of a delegable contract from an allowed root is refused once
// vetoed, while a second subject of the same contract shape still passes.
func TestAuthorizeVetoRefusesAManagementSubject(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	root := astral.GenerateIdentity()
	expelled := astral.GenerateIdentity()
	sibling := astral.GenerateIdentity()
	allowRoot(mod, root)
	seedContract(t, mod, root, expelled, testClause(1))
	seedContract(t, mod, root, sibling, testClause(1))

	if !mod.Authorize(ctx, action(expelled)) {
		t.Fatal("expelled: want allow before the veto")
	}
	vetoing(mod, expelled)

	if mod.Authorize(ctx, action(expelled)) {
		t.Fatal("expelled: want deny - its contract still permits the action")
	}
	if !mod.Authorize(ctx, action(sibling)) {
		t.Fatal("sibling: want allow - same contract shape, not vetoed")
	}
}

// TestAuthorizeVetoRefusesAChainThroughAVetoedIssuer: a leaf whose only path
// runs through a vetoed issuer is refused, one with an independent path is not,
// and the vetoed issuer's own walk does not end the leaf's other contracts.
func TestAuthorizeVetoRefusesAChainThroughAVetoedIssuer(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	root := astral.GenerateIdentity()
	vetoed := astral.GenerateIdentity()
	clean := astral.GenerateIdentity()
	onlyVia := astral.GenerateIdentity()
	both := astral.GenerateIdentity()
	allowRoot(mod, root)
	seedContract(t, mod, root, vetoed, testClause(1))
	seedContract(t, mod, root, clean, testClause(1))
	seedContract(t, mod, vetoed, onlyVia, testClause(0))
	seedContract(t, mod, vetoed, both, testClause(0))
	seedContract(t, mod, clean, both, testClause(0))

	for _, id := range []*astral.Identity{onlyVia, both} {
		if !mod.Authorize(ctx, action(id)) {
			t.Fatalf("%v: want allow before the veto", id)
		}
	}
	vetoing(mod, vetoed)

	if mod.Authorize(ctx, action(onlyVia)) {
		t.Fatal("onlyVia: want deny - its issuer is vetoed")
	}
	if !mod.Authorize(ctx, action(both)) {
		t.Fatal("both: want allow - the path through the clean issuer stands")
	}
	if !mod.Authorize(ctx, action(clean)) {
		t.Fatal("clean: want allow")
	}
}

// TestAuthorizeVetoLiftsWithTheSet: the veto is asked at each authorization, so
// an identity it stops naming is allowed again, and the actor of a refused walk
// is left as it was.
func TestAuthorizeVetoLiftsWithTheSet(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	root := astral.GenerateIdentity()
	mid := astral.GenerateIdentity()
	leaf := astral.GenerateIdentity()
	allowRoot(mod, root)
	seedContract(t, mod, root, mid, testClause(1))
	seedContract(t, mod, mid, leaf, testClause(0))
	set := vetoing(mod, mid)

	refused := action(leaf)
	if mod.Authorize(ctx, refused) {
		t.Fatal("leaf: want deny while mid is vetoed")
	}
	if !refused.Actor().IsEqual(leaf) {
		t.Fatal("actor not restored after a vetoed walk")
	}

	delete(set, mid.String())
	if !mod.Authorize(ctx, action(leaf)) {
		t.Fatal("leaf: want allow once the veto lifts")
	}
}

// TestAuthorizeVetoRefusesSudo: a vetoed actor gets no sudo, not even as itself.
func TestAuthorizeVetoRefusesSudo(t *testing.T) {
	mod := testModule(t)
	mod.Add(authmod.Func[*shellapi.SudoAction](isSelf))
	ctx := astral.NewContext(nil)
	user := astral.GenerateIdentity()
	wallet := astral.GenerateIdentity()

	if !mod.Authorize(ctx, sudoAction(wallet, wallet)) {
		t.Fatal("wallet: want sudo as itself before the veto")
	}
	vetoing(mod, wallet)

	if mod.Authorize(ctx, sudoAction(wallet, wallet)) {
		t.Fatal("wallet: want deny - the veto names it")
	}
	if !mod.Authorize(ctx, sudoAction(user, user)) {
		t.Fatal("user: want sudo as itself - not vetoed")
	}
}

// TestAuthorizeVetoPrecedesTheExternalAuthority: no question about a vetoed actor reaches the authority.
func TestAuthorizeVetoPrecedesTheExternalAuthority(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	vetoedActor := astral.GenerateIdentity()
	other := astral.GenerateIdentity()

	stub := withAuthority(t, mod)
	stub.allow = map[string]bool{vetoedActor.String(): true, other.String(): true}

	if !mod.Authorize(ctx, action(vetoedActor)) {
		t.Fatal("want allow from the authority before the veto")
	}
	stub.asked = nil
	vetoing(mod, vetoedActor)

	if mod.Authorize(ctx, action(vetoedActor)) {
		t.Fatal("vetoed actor: want deny though the authority allows it")
	}
	if stub.askedAbout(vetoedActor) {
		t.Fatalf("the authority was asked about a vetoed identity: %v", stub.asked)
	}
	if !mod.Authorize(ctx, action(other)) {
		t.Fatal("other: want allow from the authority - no veto names it")
	}
}

// TestFuncAnswersOnlyTheCaller: a Func row for an action allows its actor as the caller, and no contract from it
// passes the action on.
func TestFuncAnswersOnlyTheCaller(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	root, leaf := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod.Add(authmod.Func[*testAction](func(_ *astral.Context, a *testAction) bool { return a.Actor().IsEqual(root) }))
	seedContract(t, mod, root, leaf, testClause(1))

	if !mod.Authorize(ctx, action(root)) {
		t.Fatal("root: want allow as the caller")
	}
	if mod.Authorize(ctx, action(leaf)) {
		t.Fatal("leaf: want deny - a Func row does not answer for an issuer")
	}
	if mod.AuthorizeIssuer(ctx, action(root)) {
		t.Fatal("root as issuer: want deny")
	}
}

// TestDelegableAnswersTheIssuerToo: a Delegable row allows its actor as the caller and as the issuer of a contract, at
// any hop the delegation of the clauses covers, and refuses every other actor and issuer.
func TestDelegableAnswersTheIssuerToo(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	root, mid, leaf := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	below, stranger, subject := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod.Add(authmod.Delegable[*testAction](func(_ *astral.Context, a authapi.Authorizable) bool { return a.Actor().IsEqual(root) }))
	seedContract(t, mod, root, mid, testClause(1))
	seedContract(t, mod, mid, leaf, testClause(0))
	seedContract(t, mod, leaf, below, testClause(0))
	seedContract(t, mod, stranger, subject, testClause(1))

	for _, c := range []struct {
		name  string
		actor *astral.Identity
		want  bool
	}{
		{"root", root, true},
		{"the subject of root", mid, true},
		{"the subject of a delegable clause's holder", leaf, true},
		{"the subject of an undelegable clause's holder", below, false},
		{"a stranger", stranger, false},
		{"the subject of a stranger", subject, false},
	} {
		if got := mod.Authorize(ctx, action(c.actor)); got != c.want {
			t.Errorf("%s: Authorize = %v; want %v", c.name, got, c.want)
		}
	}
	if !mod.AuthorizeIssuer(ctx, action(root)) {
		t.Error("root as issuer: want allow")
	}
	if mod.AuthorizeIssuer(ctx, action(stranger)) {
		t.Error("a stranger as issuer: want deny")
	}
}

// TestByRoleAnswersAnIssuerOnlyForAChainRoot: an unmarked role backs an action for the caller alone; a role marked
// ChainRoot backs it down a chain too.
func TestByRoleAnswersAnIssuerOnlyForAChainRoot(t *testing.T) {
	ctx := astral.NewContext(nil)
	root, leaf := astral.GenerateIdentity(), astral.GenerateIdentity()

	mod := testModule(t)
	mod.Add(
		authmod.Func[*testRole](func(_ *astral.Context, r *testRole) bool { return r.Actor().IsEqual(root) }),
		authmod.ByRole[*testRole, *testAction](),
	)
	seedContract(t, mod, root, leaf, testClause(0))
	if !mod.Authorize(ctx, action(root)) {
		t.Fatal("root: want allow through the unmarked role")
	}
	if mod.Authorize(ctx, action(leaf)) {
		t.Fatal("leaf: want deny - the unmarked role does not root a chain")
	}

	mod = testModule(t)
	allowRoot(mod, root)
	seedContract(t, mod, root, leaf, testClause(0))
	if !mod.Authorize(ctx, action(leaf)) {
		t.Fatal("leaf: want allow - the chain-root role answers for the issuer")
	}
}

// TestRoleRowsAnswerAtAnyHop: a role clause is vouched for by the issuer's own rows for the role, whether a Func row
// or a ByRole row over another role, and neither needs the marker.
func TestRoleRowsAnswerAtAnyHop(t *testing.T) {
	ctx := astral.NewContext(nil)
	root, leaf := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := testModule(t)
	mod.Add(
		authmod.Func[*testRole](func(_ *astral.Context, r *testRole) bool { return r.Actor().IsEqual(root) }),
		authmod.ByRole[*testRole, *testRootRole](),
	)
	seedContract(t, mod, root, leaf, &authapi.Clause{Type: "test.role"}, &authapi.Clause{Type: "test.root_role"})

	if !mod.Authorize(ctx, &testRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(leaf)}}) {
		t.Fatal("leaf: want test.role through the Func row of its issuer")
	}
	if !mod.Authorize(ctx, &testRootRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(leaf)}}) {
		t.Fatal("leaf: want test.root_role through the ByRole row of its issuer")
	}
}

// TestHandlersSeeTheirHop: a handler reads the hop it answers at, and the role a ByRole row asks starts a fresh walk
// at 0.
func TestHandlersSeeTheirHop(t *testing.T) {
	ctx := astral.NewContext(nil)
	root, leaf := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := testModule(t)
	var roleHops []int
	mod.Add(
		authmod.Func[*testRootRole](func(ctx *astral.Context, r *testRootRole) bool {
			roleHops = append(roleHops, authmod.HopsBelow(ctx))
			return r.Actor().IsEqual(root)
		}),
		authmod.ByRole[*testRootRole, *testAction](func(ctx *astral.Context, a *testAction) bool {
			return authmod.HopsBelow(ctx) == 1
		}),
	)
	seedContract(t, mod, root, leaf, testClause(0))

	if !mod.Authorize(ctx, action(leaf)) {
		t.Fatal("leaf: want allow - the limit sees hop 1")
	}
	if len(roleHops) == 0 || slices.ContainsFunc(roleHops, func(h int) bool { return h != 0 }) {
		t.Fatalf("the role was asked at hops %v; want 0", roleHops)
	}
	if mod.Authorize(ctx, action(root)) {
		t.Fatal("root: want deny - the limit sees hop 0")
	}
}
