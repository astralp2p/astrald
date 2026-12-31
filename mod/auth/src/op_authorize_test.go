package auth

import (
	"io"
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// askNode sends question to auth.authorize as caller, over origin, and returns the first answer.
func askNode(t *testing.T, mod *Module, caller *astral.Identity, origin string, question astral.Object) astral.Object {
	t.Helper()

	op, err := routing.NewOp(mod.OpAuthorize)
	if err != nil {
		t.Fatal(err)
	}
	q := astral.Launch(query.New(caller, astral.GenerateIdentity(), authapi.MethodAuthorize, nil))
	q.Extra.Set("origin", origin)
	out, outWriter := io.Pipe()
	in, err := op.RouteQuery(astral.NewContext(nil), q, outWriter)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		_ = out.Close()
	})
	// why a goroutine: an op that refuses the caller answers without reading the question.
	go func() { _ = channel.NewSender(in).Send(question) }()
	return receiveAuthz(t, channel.NewReceiver(out))
}

// askRig is a module that lets app ask, and whose authority for test.action and typ allows node alone.
func askRig(t *testing.T, typ string) (mod *Module, stub *stubAsk, app, node *astral.Identity) {
	t.Helper()

	app, node = astral.GenerateIdentity(), astral.GenerateIdentity()
	mod = admitModule(t)
	mod.Add(authmod.Func[*authapi.AskAuthorizationAction](func(_ *astral.Context, a *authapi.AskAuthorizationAction) bool {
		return a.Actor().IsEqual(app)
	}))
	stub = &stubAsk{allow: map[string]bool{node.String(): true}}
	mod.AddExternalAuthorizer("test.action", nil, ExternalConfig{}, stub)
	mod.AddExternalAuthorizer(typ, nil, ExternalConfig{}, stub)
	return mod, stub, app, node
}

func TestOpAuthorizeAnswersAboutTheActorOfTheAction(t *testing.T) {
	const typ = "test.app.asked_action"
	registerAction(t, typ)
	mod, _, app, node := askRig(t, typ)

	for _, q := range []func(*astral.Identity) astral.Object{
		func(id *astral.Identity) astral.Object { return action(id) },
		func(id *astral.Identity) astral.Object { return appAction(t, typ, id) },
	} {
		requireAuthzAck(t, askNode(t, mod, app, astral.OriginLocal, q(node)))
		// note: app may ask, and may not take the action itself.
		requireAuthzNotPermitted(t, askNode(t, mod, app, "", q(app)))
	}
}

func TestOpAuthorizeRefusesACallerBeforeTheWalk(t *testing.T) {
	mod, stub, app, node := askRig(t, "test.app.unused")

	requireAuthzNotPermitted(t, askNode(t, mod, astral.GenerateIdentity(), astral.OriginLocal, action(node)))
	for _, origin := range []string{astral.OriginNetwork, astral.OriginMCP, "new"} {
		requireAuthzError(t, askNode(t, mod, app, origin, action(node)), "origin not allowed: "+origin)
	}
	if len(stub.asked) != 0 {
		t.Fatalf("the authority was asked about %v", stub.asked)
	}
}

func TestOpAuthorizeRefusesWhatIsNoAction(t *testing.T) {
	mod, _, app, node := askRig(t, "test.app.unused")
	check := authapi.NewCheck(node)

	for _, c := range []struct {
		question astral.Object
		answer   string
	}{
		{&testRole{RoleCheck: authapi.RoleCheck{Check: check}}, "test.role is a role"},
		{&check, "mod.auth.check is not an action"},
		{astral.NewString8("x"), "string8 is not an action"},
		{&authapi.ConstrainedAction{Action: action(node)}, "mod.auth.constrained_action is not an action"},
		{&astral.EOS{}, "eos is not an action"},
	} {
		requireAuthzError(t, askNode(t, mod, app, astral.OriginLocal, c.question), c.answer)
	}
}

// TestOpAuthorizeIsNoLocalQueryOfTheActor: a rule that a local query passes does not pass for the actor asked about,
// who made no query.
func TestOpAuthorizeIsNoLocalQueryOfTheActor(t *testing.T) {
	mod, _, app, _ := askRig(t, "test.app.unused")
	manager := astral.GenerateIdentity()
	mod.Add(authmod.Func[*testAction](func(ctx *astral.Context, a *testAction) bool {
		return authmod.IsLocalQuery(ctx) && a.Actor().IsEqual(manager)
	}))

	requireAuthzNotPermitted(t, askNode(t, mod, app, astral.OriginLocal, action(manager)))
}
