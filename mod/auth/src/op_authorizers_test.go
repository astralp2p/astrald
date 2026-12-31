package auth

import (
	"io"
	"net/url"
	"strings"
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// authzOpRig is a module whose assignments persist in node and whose
// authorizer management is granted to admin alone.
type authzOpRig struct {
	mod          *Module
	node         *leafNode
	admin, other *astral.Identity
}

func newAuthzOpRig(t *testing.T, configured ...*authapi.AuthorizerAssignment) *authzOpRig {
	t.Helper()

	r := &authzOpRig{node: &leafNode{}, admin: astral.GenerateIdentity(), other: astral.GenerateIdentity()}
	r.mod = boundModule(t, r.node, configured)
	// note: the production grant lives in mod/sys and mod/user; the ops only need some handler for the action.
	r.mod.Add(authmod.Func[*authapi.ManageAuthorizerAction](func(_ *astral.Context, a *authapi.ManageAuthorizerAction) bool {
		return a.Actor().IsEqual(r.admin)
	}))
	return r
}

// routeAuthzOp routes the named op from caller with the given query arguments
// and returns a receiver of the op's answers.
func routeAuthzOp(t *testing.T, mod *Module, caller *astral.Identity, name string, args url.Values) channel.Receiver {
	t.Helper()

	var fn any
	switch name {
	case "auth.list_authorizers":
		fn = mod.OpListAuthorizers
	case "auth.add_authorizer":
		fn = mod.OpAddAuthorizer
	case "auth.set_authorizer":
		fn = mod.OpSetAuthorizer
	case "auth.remove_authorizer":
		fn = mod.OpRemoveAuthorizer
	default:
		t.Fatalf("unknown op %q", name)
	}
	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	qs := name
	if len(args) > 0 {
		qs += "?" + args.Encode()
	}
	q := astral.Launch(query.New(caller, astral.GenerateIdentity(), qs, nil))
	out, outWriter := io.Pipe()
	in, err := op.RouteQuery(astral.NewContext(nil), q, outWriter)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		_ = out.Close()
	})
	return channel.NewReceiver(out)
}

func receiveAuthz(t *testing.T, rcv channel.Receiver) astral.Object {
	t.Helper()
	obj, err := rcv.Receive()
	if err != nil {
		t.Fatalf("receive: %v", err)
	}
	return obj
}

func requireAuthzNotPermitted(t *testing.T, obj astral.Object) {
	t.Helper()
	if msg, ok := obj.(*astral.ErrorMessage); !ok || msg.Error() != authapi.ErrNotPermitted.Error() {
		t.Fatalf("answered %v; want %v", obj, authapi.ErrNotPermitted)
	}
}

func requireAuthzError(t *testing.T, obj astral.Object, contains string) {
	t.Helper()
	msg, ok := obj.(*astral.ErrorMessage)
	if !ok || msg.Error() == authapi.ErrNotPermitted.Error() || !strings.Contains(msg.Error(), contains) {
		t.Fatalf("answered %v; want a failure other than a refusal, containing %q", obj, contains)
	}
}

func requireAuthzAck(t *testing.T, obj astral.Object) {
	t.Helper()
	if _, ok := obj.(*astral.Ack); !ok {
		t.Fatalf("answered %v; want Ack", obj)
	}
}

func TestListAuthorizersRefusesACallerWithoutTheGrant(t *testing.T) {
	r := newAuthzOpRig(t)

	rcv := routeAuthzOp(t, r.mod, r.other, "auth.list_authorizers", nil)

	requireAuthzNotPermitted(t, receiveAuthz(t, rcv))
}

func TestListAuthorizersStreamsAssignmentsWithoutTheirToken(t *testing.T) {
	r := newAuthzOpRig(t, &authapi.AuthorizerAssignment{
		Action: "test.action", Endpoint: "https://authz.example/a", TokenValue: "secret",
	})

	rcv := routeAuthzOp(t, r.mod, r.admin, "auth.list_authorizers", nil)

	listed, ok := receiveAuthz(t, rcv).(*authapi.AuthorizerAssignment)
	if !ok {
		t.Fatal("the first answer is not an assignment")
	}
	if listed.Action != "test.action" || listed.Endpoint != "https://authz.example/a" || listed.TokenValue != "" {
		t.Fatalf("listed %+v; want the assignment with an empty token", listed)
	}
	if _, ok := receiveAuthz(t, rcv).(*astral.EOS); !ok {
		t.Fatal("the stream did not end with EOS")
	}
	if got := r.mod.assignments(); len(got) != 1 || got[0].TokenValue != "secret" {
		t.Fatalf("listing altered the stored assignment: %+v", got)
	}
}

func TestListAuthorizersAnswersEOSAloneWhenThereAreNone(t *testing.T) {
	r := newAuthzOpRig(t)

	rcv := routeAuthzOp(t, r.mod, r.admin, "auth.list_authorizers", nil)

	if obj := receiveAuthz(t, rcv); !isAuthzEOS(obj) {
		t.Fatalf("answered %v; want EOS", obj)
	}
}

func isAuthzEOS(obj astral.Object) bool {
	_, ok := obj.(*astral.EOS)
	return ok
}

func TestRemoveAuthorizerRefusesACallerWithoutTheGrant(t *testing.T) {
	r := newAuthzOpRig(t, &authapi.AuthorizerAssignment{Action: "test.action", Endpoint: "https://authz.example/a"})

	rcv := routeAuthzOp(t, r.mod, r.other, "auth.remove_authorizer", url.Values{"action": {"test.action"}})

	requireAuthzNotPermitted(t, receiveAuthz(t, rcv))
	if got := endpointOf(t, r.mod, "test.action", nil); got == "" {
		t.Fatal("a refused removal dropped the assignment")
	}
}

func TestRemoveAuthorizerAnswersAnUnresolvableActor(t *testing.T) {
	r := newAuthzOpRig(t, &authapi.AuthorizerAssignment{Action: "test.action", Endpoint: "https://authz.example/a"})

	rcv := routeAuthzOp(t, r.mod, r.admin, "auth.remove_authorizer", url.Values{"action": {"test.action"}, "actor": {"nobody"}})

	requireAuthzError(t, receiveAuthz(t, rcv), "")
	if got := endpointOf(t, r.mod, "test.action", nil); got == "" {
		t.Fatal("an unresolved actor removed the action-wide assignment")
	}
}

func TestRemoveAuthorizerDropsTheAssignment(t *testing.T) {
	r := newAuthzOpRig(t, &authapi.AuthorizerAssignment{Action: "test.action", Endpoint: "https://authz.example/a"})

	rcv := routeAuthzOp(t, r.mod, r.admin, "auth.remove_authorizer", url.Values{"action": {"test.action"}})

	requireAuthzAck(t, receiveAuthz(t, rcv))
	if got := endpointOf(t, r.mod, "test.action", nil); got != "" {
		t.Fatalf("the removed assignment still answers at %q", got)
	}
	if got := r.mod.assignments(); len(got) != 0 {
		t.Fatalf("the removed assignment is still persisted: %+v", got)
	}
}

func TestRemoveAuthorizerKeepsTheAssignmentWhenPersistenceFails(t *testing.T) {
	r := newAuthzOpRig(t, &authapi.AuthorizerAssignment{Action: "test.action", Endpoint: "https://authz.example/a"})
	r.node.mu.Lock()
	r.node.failSet = true
	r.node.mu.Unlock()

	rcv := routeAuthzOp(t, r.mod, r.admin, "auth.remove_authorizer", url.Values{"action": {"test.action"}})

	requireAuthzError(t, receiveAuthz(t, rcv), "disk full")
	if got := endpointOf(t, r.mod, "test.action", nil); got != "https://authz.example/a" {
		t.Fatalf("an unsaved removal was applied; endpoint is %q", got)
	}
}

func TestSetAuthorizerRefusesACallerWithoutTheGrant(t *testing.T) {
	r := newAuthzOpRig(t)

	rcv := routeAuthzOp(t, r.mod, r.other, "auth.set_authorizer", url.Values{
		"action": {"test.action"}, "endpoint": {"https://authz.example/a"},
	})

	requireAuthzNotPermitted(t, receiveAuthz(t, rcv))
	r.node.mu.Lock()
	written := r.node.obj != nil
	r.node.mu.Unlock()
	if written {
		t.Fatal("a refused caller wrote the tree node")
	}
	if got := r.mod.assignments(); len(got) != 0 {
		t.Fatalf("a refused caller set an assignment: %+v", got)
	}
}

func TestSetAuthorizerAnswersAnUnresolvableActor(t *testing.T) {
	r := newAuthzOpRig(t)

	rcv := routeAuthzOp(t, r.mod, r.admin, "auth.set_authorizer", url.Values{
		"action": {"test.action"}, "endpoint": {"https://authz.example/a"}, "actor": {"nobody"},
	})

	requireAuthzError(t, receiveAuthz(t, rcv), "")
	if got := r.mod.assignments(); len(got) != 0 {
		t.Fatalf("an unresolved actor left an assignment: %+v", got)
	}
}

func TestSetAuthorizerRefusesAnEndpointWithoutATransport(t *testing.T) {
	r := newAuthzOpRig(t)

	rcv := routeAuthzOp(t, r.mod, r.admin, "auth.set_authorizer", url.Values{
		"action": {"test.action"}, "endpoint": {"grpc://authz.example"},
	})

	requireAuthzError(t, receiveAuthz(t, rcv), "names no transport")
	if got := r.mod.assignments(); len(got) != 0 {
		t.Fatalf("a refused endpoint changed the assignments: %+v", got)
	}
}

func TestSetAuthorizerAppliesTheAssignment(t *testing.T) {
	r := newAuthzOpRig(t)

	rcv := routeAuthzOp(t, r.mod, r.admin, "auth.set_authorizer", url.Values{
		"action": {"test.action"}, "endpoint": {"https://authz.example/a"},
	})

	requireAuthzAck(t, receiveAuthz(t, rcv))
	if got := endpointOf(t, r.mod, "test.action", nil); got != "https://authz.example/a" {
		t.Fatalf("the action-wide endpoint is %q", got)
	}
	if got := r.mod.assignments(); len(got) != 1 {
		t.Fatalf("persisted %d assignments, want 1", len(got))
	}
}

func TestSetAuthorizerOpRefusesTheActorAsItsAuthority(t *testing.T) {
	r := newAuthzOpRig(t)
	actor := astral.GenerateIdentity()

	rcv := routeAuthzOp(t, r.mod, r.admin, "auth.set_authorizer", url.Values{
		"action": {"test.action"}, "actor": {actor.String()}, "endpoint": {"astral://" + actor.String() + ":x.authorize"},
	})

	requireAuthzError(t, receiveAuthz(t, rcv), "the authority cannot be the actor")
	if got := endpointOf(t, r.mod, "test.action", actor); got != "" {
		t.Fatalf("a self-authority assignment is applied at %q", got)
	}
}
