package auth

import (
	"errors"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func at(endpoint string) ExternalConfig {
	return ExternalConfig{Endpoint: endpoint, Timeout: 300 * time.Millisecond}
}

// hangingAsk answers nothing until its context ends.
type hangingAsk struct{ ended atomic.Bool }

func (*hangingAsk) String() string { return "stub://hanging" }

func (h *hangingAsk) Ask(ctx *astral.Context, _ astral.Object) (bool, error) {
	<-ctx.Done()
	h.ended.Store(true)
	return false, ctx.Err()
}

func TestOneYesOfSeveralAuthoritiesIsEnough(t *testing.T) {
	yes := func() authapi.AuthorizeAsk { return &stubAsk{answer: true} }
	no := func() authapi.AuthorizeAsk { return &stubAsk{} }
	fails := func() authapi.AuthorizeAsk { return &stubAsk{err: errors.New("down")} }

	for name, c := range map[string]struct {
		asks []authapi.AuthorizeAsk
		want bool
	}{
		"a yes after a no":      {[]authapi.AuthorizeAsk{no(), yes()}, true},
		"a yes before a no":     {[]authapi.AuthorizeAsk{yes(), no()}, true},
		"a yes and a failure":   {[]authapi.AuthorizeAsk{fails(), yes()}, true},
		"a yes and no answer":   {[]authapi.AuthorizeAsk{&hangingAsk{}, yes()}, true},
		"two refusals":          {[]authapi.AuthorizeAsk{no(), no()}, false},
		"a refusal, a failure":  {[]authapi.AuthorizeAsk{no(), fails()}, false},
		"a refusal, no answer":  {[]authapi.AuthorizeAsk{&hangingAsk{}, no()}, false},
		"no answer from either": {[]authapi.AuthorizeAsk{&hangingAsk{}, &hangingAsk{}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			mod := testModule(t)
			for i, ask := range c.asks {
				mod.AddExternalAuthorizer("test.action", nil, at(string(rune('a'+i))), ask)
			}

			started := time.Now()
			if got := mod.Authorize(astral.NewContext(nil), action(astral.GenerateIdentity())); got != c.want {
				t.Fatalf("authorized %v; want %v", got, c.want)
			}
			// why 550ms: two waits of 300ms one after the other take 600ms.
			if took := time.Since(started); took > 550*time.Millisecond {
				t.Fatalf("took %v; the authorities were not asked at once", took)
			}
		})
	}
}

// TestAYesEndsTheOtherQuestions: the walk does not wait for an authority that hangs, and ends its question.
func TestAYesEndsTheOtherQuestions(t *testing.T) {
	mod := testModule(t)
	hanging := &hangingAsk{}
	mod.AddExternalAuthorizer("test.action", nil, ExternalConfig{Endpoint: "a", Timeout: time.Minute}, hanging)
	mod.AddExternalAuthorizer("test.action", nil, at("b"), &stubAsk{answer: true})

	if !mod.Authorize(astral.NewContext(nil), action(astral.GenerateIdentity())) {
		t.Fatal("refused")
	}
	for deadline := time.Now().Add(2 * time.Second); !hanging.ended.Load(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the other question is still open")
		}
	}
}

// endpoints returns the endpoints applied for the action and actor, and fails when the saved ones differ.
func endpoints(t *testing.T, mod *Module, actor *astral.Identity) map[string]string {
	t.Helper()

	applied := map[string]string{}
	list, _ := mod.external.Get(externalKey("test.action", actor))
	for _, h := range list {
		applied[h.config.Endpoint] = h.config.TokenValue
	}
	saved := 0
	for _, a := range mod.assignments() {
		if externalKey(string(a.Action), a.Actor) != externalKey("test.action", actor) {
			continue
		}
		saved++
		if token, ok := applied[string(a.Endpoint)]; !ok || token != string(a.TokenValue) {
			t.Fatalf("saved %v, which is not applied: %v", a.Endpoint, applied)
		}
	}
	if saved != len(applied) || len(list) != len(applied) {
		t.Fatalf("%d saved, %d applied, %d endpoints", saved, len(list), len(applied))
	}
	return applied
}

// TestAddSetAndRemoveSeveralAuthorizers: add keeps the others and updates its own endpoint, set replaces all, remove
// takes one endpoint or all, and a restart keeps the result.
func TestAddSetAndRemoveSeveralAuthorizers(t *testing.T) {
	r := newAuthzOpRig(t)
	player := astral.GenerateIdentity()
	const a, b, c = "https://a.example/x", "https://b.example/x", "https://c.example/x"
	call := func(op string, args url.Values) {
		t.Helper()
		args.Set("action", "test.action")
		requireAuthzAck(t, receiveAuthz(t, routeAuthzOp(t, r.mod, r.admin, op, args)))
	}
	want := func(step string, actor *astral.Identity, want map[string]string) {
		t.Helper()
		for name, mod := range map[string]*Module{"now": r.mod, "after a restart": boundModule(t, r.node, nil)} {
			got := endpoints(t, mod, actor)
			if len(got) != len(want) {
				t.Fatalf("%s, %s: %v; want %v", step, name, got, want)
			}
			for endpoint, token := range want {
				if g, ok := got[endpoint]; !ok || g != token {
					t.Fatalf("%s, %s: %v; want %v", step, name, got, want)
				}
			}
		}
	}

	call("auth.add_authorizer", url.Values{"endpoint": {a}})
	call("auth.add_authorizer", url.Values{"endpoint": {b}})
	call("auth.add_authorizer", url.Values{"endpoint": {a}, "actor": {player.String()}})
	want("add", nil, map[string]string{a: "", b: ""})
	call("auth.add_authorizer", url.Values{"endpoint": {a}, "token": {"s3cr3t"}})
	want("add again", nil, map[string]string{a: "s3cr3t", b: ""})
	call("auth.remove_authorizer", url.Values{"endpoint": {a}})
	want("remove one", nil, map[string]string{b: ""})
	call("auth.remove_authorizer", url.Values{"endpoint": {c}})
	want("remove an absent one", nil, map[string]string{b: ""})
	call("auth.add_authorizer", url.Values{"endpoint": {a}})
	call("auth.set_authorizer", url.Values{"endpoint": {c}})
	want("set", nil, map[string]string{c: ""})
	call("auth.add_authorizer", url.Values{"endpoint": {a}})
	call("auth.remove_authorizer", url.Values{})
	want("remove all", nil, nil)
	want("the actor's own", player, map[string]string{a: ""})
	call("auth.remove_authorizer", url.Values{"endpoint": {a}, "actor": {player.String()}})
	want("remove the actor's last", player, nil)
	if _, ok := r.mod.external.Get(externalKey("test.action", player)); ok {
		t.Fatal("an empty list keeps the actor from the action-wide authorizers")
	}
}

func TestAddAuthorizerRefusals(t *testing.T) {
	r := newAuthzOpRig(t)
	args := url.Values{"action": {"test.action"}, "endpoint": {"https://authz.example/a"}}
	requireAuthzNotPermitted(t, receiveAuthz(t, routeAuthzOp(t, r.mod, r.other, "auth.add_authorizer", args)))

	args.Set("action", "mod.shell.sudo_action")
	requireAuthzError(t, receiveAuthz(t, routeAuthzOp(t, r.mod, r.admin, "auth.add_authorizer", args)), "is decided by the node alone")

	args = url.Values{"action": {"test.action"}, "endpoint": {"astral://" + r.other.String() + ":x"}, "actor": {r.other.String()}}
	requireAuthzError(t, receiveAuthz(t, routeAuthzOp(t, r.mod, r.admin, "auth.add_authorizer", args)), "the authority cannot be the actor")
	if got := r.mod.assignments(); len(got) != 0 {
		t.Fatalf("a refusal left %+v", got)
	}
}

// TestConfigurationReplacesEveryAuthorizerOfItsKey: auth.yaml names two authorizers for one action, and both replace
// what was saved for it.
func TestConfigurationReplacesEveryAuthorizerOfItsKey(t *testing.T) {
	node := &leafNode{}
	first := boundModule(t, node, nil)
	for _, endpoint := range []astral.String8{"astral://old1:x", "astral://old2:x"} {
		if err := first.AddAuthorizer(astral.NewContext(nil), &authapi.AuthorizerAssignment{Action: "test.action", Endpoint: endpoint}); err != nil {
			t.Fatal(err)
		}
	}

	second := boundModule(t, node, []*authapi.AuthorizerAssignment{
		{Action: "test.action", Endpoint: "astral://yaml1:x"}, {Action: "test.action", Endpoint: "astral://yaml2:x"},
	})
	got := endpoints(t, second, nil)
	_, one := got["astral://yaml1:x"]
	_, two := got["astral://yaml2:x"]
	if len(got) != 2 || !one || !two {
		t.Fatalf("applied %v; want the two of auth.yaml", got)
	}
}

// lateNode reports writes to a follower only when told to.
type lateNode struct {
	leafNode
	updates chan astral.Object
}

func (n *lateNode) Get(ctx *astral.Context, follow bool) (<-chan astral.Object, error) {
	if !follow {
		return n.leafNode.Get(ctx, false)
	}
	n.updates <- &astral.Nil{}
	return n.updates, nil
}

// TestALateTreeUpdateLosesNoAuthorizer: the tree reports an older set after a newer one was written, and the next
// change still starts from the newer one.
func TestALateTreeUpdateLosesNoAuthorizer(t *testing.T) {
	node := &lateNode{updates: make(chan astral.Object, 4)}
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	if err := mod.authorizers.Bind(ctx, node); err != nil {
		t.Fatal(err)
	}
	add := func(endpoint astral.String8) {
		t.Helper()
		if err := mod.AddAuthorizer(ctx, &authapi.AuthorizerAssignment{Action: "test.action", Endpoint: endpoint}); err != nil {
			t.Fatal(err)
		}
	}

	add("https://a.example/x")
	add("https://b.example/x")
	node.updates <- &authmod.AuthorizerAssignments{}
	for deadline := time.Now().Add(2 * time.Second); len(mod.authorizers.Get().Assignments) != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the older set did not reach the value")
		}
	}
	add("https://c.example/x")

	if got := node.obj.(*authmod.AuthorizerAssignments).Assignments; len(got) != 3 {
		t.Fatalf("saved %d authorizers; want 3", len(got))
	}
}
