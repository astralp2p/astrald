package auth

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/astral"
)

func countingSudo(verdict bool) (TypedHandler, *int) {
	calls := new(int)
	return Func[*shell.SudoAction](func(_ *astral.Context, _ *shell.SudoAction) bool {
		*calls++
		return verdict
	}), calls
}

func anyone(*astral.Context, auth.Authorizable) bool { return true }

func TestFuncActionType(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"SudoAction", Func[*shell.SudoAction](anyone).ActionType(), "mod.shell.sudo_action"},
		{"OpenShellAction", Func[*shell.OpenShellAction](anyone).ActionType(), shell.OpenShellAction{}.ObjectType()},
	}

	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s: ActionType() = %q, want %q", c.name, c.got, c.want)
		}
	}
}

func TestFuncTakesATypedPredicateOrOneOverAnyAuthorizable(t *testing.T) {
	ctx := astral.NewContext(nil)
	id := astral.GenerateIdentity()
	isSelf := func(_ *astral.Context, a *shell.SudoAction) bool { return a.AsID.IsEqual(a.Actor()) }
	isID := func(_ *astral.Context, a auth.Authorizable) bool { return a.Actor().IsEqual(id) }

	for name, h := range map[string]TypedHandler{
		"typed":            Func[*shell.SudoAction](isSelf),
		"any Authorizable": Func[*shell.SudoAction](isID),
	} {
		if !h.Authorize(ctx, &shell.SudoAction{Check: auth.NewCheck(id), AsID: id}) {
			t.Errorf("%s: Authorize = false, want true", name)
		}
		if h.Authorize(ctx, &shell.SudoAction{Check: auth.NewCheck(astral.GenerateIdentity()), AsID: id}) {
			t.Errorf("%s: Authorize = true for another actor, want false", name)
		}
		if h.Authorize(ctx, &shell.OpenShellAction{Check: auth.NewCheck(id)}) {
			t.Errorf("%s: Authorize(OpenShellAction) = true, want false", name)
		}
	}
}

func TestFuncAuthorizeRefusesAnotherActionType(t *testing.T) {
	f, calls := countingSudo(true)
	other := &shell.OpenShellAction{Check: auth.NewCheck(astral.GenerateIdentity())}

	if f.Authorize(astral.NewContext(nil), other) {
		t.Fatal("Authorize(OpenShellAction) = true, want false")
	}
	if *calls != 0 {
		t.Fatalf("wrapped func called %d times for another action type, want 0", *calls)
	}
}

func TestFuncAuthorizeReturnsTheFuncResult(t *testing.T) {
	for _, verdict := range []bool{true, false} {
		f, calls := countingSudo(verdict)
		id := astral.GenerateIdentity()
		action := &shell.SudoAction{Check: auth.NewCheck(id), AsID: id}

		if got := f.Authorize(astral.NewContext(nil), action); got != verdict {
			t.Errorf("Authorize(SudoAction) = %v, want %v", got, verdict)
		}
		if *calls != 1 {
			t.Errorf("wrapped func called %d times, want 1", *calls)
		}
	}
}

func TestNodeLocalMarksAndDelegates(t *testing.T) {
	f, calls := countingSudo(true)

	var plain TypedHandler = f
	if _, ok := plain.(interface{ NodeLocal() }); ok {
		t.Fatal("a plain Func carries the NodeLocal marker")
	}

	local := NodeLocal(f)
	if _, ok := local.(interface{ NodeLocal() }); !ok {
		t.Fatal("NodeLocal(f) does not carry the NodeLocal marker")
	}

	if got, want := local.ActionType(), f.ActionType(); got != want {
		t.Fatalf("NodeLocal(f).ActionType() = %q, want %q", got, want)
	}

	ctx := astral.NewContext(nil)
	id := astral.GenerateIdentity()
	if !local.Authorize(ctx, &shell.SudoAction{Check: auth.NewCheck(id), AsID: id}) {
		t.Fatal("NodeLocal(f).Authorize(SudoAction) = false, want the wrapped func's true")
	}
	if *calls != 1 {
		t.Fatalf("wrapped func called %d times, want 1", *calls)
	}

	if local.Authorize(ctx, &shell.OpenShellAction{Check: auth.NewCheck(id)}) {
		t.Fatal("NodeLocal(f).Authorize(OpenShellAction) = true, want false")
	}
	if *calls != 1 {
		t.Fatalf("wrapped func called %d times after another action type, want 1", *calls)
	}
}

func TestChainIssuerMarksAndDelegates(t *testing.T) {
	f, calls := countingSudo(true)

	issuer := ChainIssuer(f)
	if _, ok := issuer.(interface{ ChainIssuer() }); !ok {
		t.Fatal("ChainIssuer(f) does not carry the ChainIssuer marker")
	}
	if _, ok := issuer.(interface{ NodeLocal() }); ok {
		t.Fatal("ChainIssuer(f) carries the NodeLocal marker")
	}
	if _, ok := NodeLocal(f).(interface{ ChainIssuer() }); ok {
		t.Fatal("NodeLocal(f) carries the ChainIssuer marker")
	}

	if got, want := issuer.ActionType(), f.ActionType(); got != want {
		t.Fatalf("ChainIssuer(f).ActionType() = %q, want %q", got, want)
	}

	id := astral.GenerateIdentity()
	if !issuer.Authorize(astral.NewContext(nil), &shell.SudoAction{Check: auth.NewCheck(id), AsID: id}) {
		t.Fatal("ChainIssuer(f).Authorize(SudoAction) = false, want the wrapped func's true")
	}
	if *calls != 1 {
		t.Fatalf("wrapped func called %d times, want 1", *calls)
	}
}
