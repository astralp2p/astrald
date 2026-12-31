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
		{"Delegable SudoAction", Delegable[*shell.SudoAction](anyone).ActionType(), "mod.shell.sudo_action"},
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

func TestDelegableRefusesAnotherActionType(t *testing.T) {
	h := Delegable[*shell.SudoAction](anyone)
	id := astral.GenerateIdentity()

	if !h.Authorize(astral.NewContext(nil), &shell.SudoAction{Check: auth.NewCheck(id)}) {
		t.Error("Authorize(SudoAction) = false, want true")
	}
	if h.Authorize(astral.NewContext(nil), &shell.OpenShellAction{Check: auth.NewCheck(id)}) {
		t.Error("Authorize(OpenShellAction) = true, want false")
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
