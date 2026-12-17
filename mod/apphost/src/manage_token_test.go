package apphost

import (
	"io"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
)

// adminManageAppsOp is one row of the ManageTokenAction surface in mod/apphost: the
// op, a query that binds its required arguments, and the identity it names.
type adminManageAppsOp struct {
	name     string
	op       func(*Module) any
	args     string
	identity *astral.Identity
}

func adminManageAppsOps() []adminManageAppsOp {
	id := astral.GenerateIdentity()
	return []adminManageAppsOp{
		{"apphost.create_token", func(m *Module) any { return m.OpCreateToken }, "?identity=" + id.String(), id},
		{"apphost.list_tokens", func(m *Module) any { return m.OpListTokens }, "?identity=" + id.String(), id},
		{"apphost.list_tokens", func(m *Module) any { return m.OpListTokens }, "", nil},
		{"apphost.delete_token", func(m *Module) any { return m.OpDeleteToken }, "?token=k7m2q5x9r3v4n8p1", nil},
	}
}

// TestManageTokenRefusesCallerWithoutPermits: every token op must ask before it reads
// or changes a token, and must reject when the answer is no.
//
// The module is a bare struct — no database, no logger. An op that reached past
// its authorization check would panic on a nil field, so "touches no token" is
// enforced by construction as well as by the byte count.
func TestManageTokenRefusesCallerWithoutPermits(t *testing.T) {
	caller := astral.GenerateIdentity()

	for _, op := range adminManageAppsOps() {
		t.Run(op.name+op.args, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority, Dir: &namingDir{}}}
			w := newRecordingWriter()

			err := route(t, op.op(mod), caller, op.name+op.args, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), auth.ErrNotPermitted.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}

			checkManageTokenAsked(t, op.name, authority, caller, op.identity)
		})
	}
}

// TestManageTokenIssuesTokenToAuthorizedCaller: the check refuses only what
// the authority refuses. An authorized caller receives the token, and the node
// holds it.
func TestManageTokenIssuesTokenToAuthorizedCaller(t *testing.T) {
	mod := testTokenModule(t)
	mod.log = log.New(nil)
	authority := &recordingAuth{verdict: true}
	mod.Auth = authority
	caller, holder := astral.GenerateIdentity(), astral.GenerateIdentity()
	w := newRecordingWriter()

	err := route(t, mod.OpCreateToken, caller, "apphost.create_token?identity="+holder.String(), w)
	if err != nil {
		t.Fatalf("apphost.create_token refused an authorized caller: %v", err)
	}
	waitAdminManageAppsAnswer(t, w)

	if w.written() == 0 {
		t.Fatal("apphost.create_token answered an authorized caller nothing")
	}

	tokens, err := mod.ListAccessTokens()
	if err != nil {
		t.Fatalf("list tokens: %v", err)
	}
	if len(tokens) != 1 || !tokens[0].Identity.IsEqual(holder) {
		t.Fatalf("the node holds %d tokens after one was issued to %v; want that one", len(tokens), holder)
	}

	checkManageTokenAsked(t, "apphost.create_token", authority, caller, holder)
}

// TestManageTokenKeepsNetworkRefusal: apphost.delete_token refuses a query
// off a link whatever the authority answers, and the token keeps authenticating.
func TestManageTokenKeepsNetworkRefusal(t *testing.T) {
	mod := testTokenModule(t)
	mod.log = log.New(nil)
	mod.Auth = &recordingAuth{verdict: true}

	token, err := mod.CreateAccessToken(astral.GenerateIdentity(), astral.Duration(time.Hour))
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	w := newRecordingWriter()
	err = routeAdminManageAppsFromNetwork(t, mod.OpDeleteToken, astral.GenerateIdentity(), "apphost.delete_token?token="+string(token.Token), w)

	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if got, want := w.refusal(t), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if _, err = mod.AuthenticateToken(string(token.Token)); err != nil {
		t.Fatalf("the token stopped authenticating after a refused delete: %v", err)
	}
}

// TestManageTokenRefusesEveryTokenOpOffALink: apphost mounts its ops on a
// router the network reaches, so every token op refuses a query off a link
// before it asks the authority.
//
// why the authority must not be asked: a caller off a link may hold
// ManageTokenAction through a contract chain, so it passes the authorization
// check. The origin refusal is the only thing standing between a link and a
// minted token.
func TestManageTokenRefusesEveryTokenOpOffALink(t *testing.T) {
	for _, op := range adminManageAppsOps() {
		t.Run(op.name+op.args, func(t *testing.T) {
			mod := testTokenModule(t)
			mod.log = log.New(nil)
			authority := &recordingAuth{verdict: true}
			mod.Auth = authority
			w := newRecordingWriter()

			err := routeAdminManageAppsFromNetwork(t, op.op(mod), astral.GenerateIdentity(), op.name+op.args, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}

			if n := len(authority.recorded()); n != 0 {
				t.Fatalf("%s asked the authority %d times about a query off a link; want none", op.name, n)
			}
		})
	}
}

// checkManageTokenAsked asserts exactly one authorization call, naming
// ManageTokenAction with the query's caller as the actor and identity as the token holder, on a context that
// carries the origin of the local query.
func checkManageTokenAsked(t *testing.T, name string, authority *recordingAuth, caller, identity *astral.Identity) {
	t.Helper()

	actions := authority.recorded()
	if len(actions) != 1 {
		t.Fatalf("%s made %d authorization calls; want exactly 1", name, len(actions))
	}

	action, ok := actions[0].(*apphost.ManageTokenAction)
	if !ok {
		t.Fatalf("%s named %q; want %q", name, actions[0].ObjectType(), apphost.ManageTokenAction{}.ObjectType())
	}

	if !action.Actor().IsEqual(caller) {
		t.Fatalf("%s named actor %v; want the caller %v", name, action.Actor(), caller)
	}
	if !action.IdentityID.IsEqual(identity) {
		t.Fatalf("%s named the tokens of %v; want %v", name, action.IdentityID, identity)
	}
	if !authority.localQuery(0) {
		t.Fatalf("%s asked without the origin of the local query", name)
	}
}

// waitAdminManageAppsAnswer waits for the op to close the caller's end, which it
// does once it has answered.
func waitAdminManageAppsAnswer(t *testing.T, w *recordingWriter) {
	t.Helper()

	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the caller's connection")
	}
}

// routeAdminManageAppsFromNetwork dispatches one query stamped as arriving over a
// link, the way mod/nodes stamps one, and returns the router's verdict.
func routeAdminManageAppsFromNetwork(t *testing.T, fn any, caller *astral.Identity, queryString string, w io.WriteCloser) error {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	q := astral.Launch(query.New(caller, caller, queryString, nil))
	q.Extra.Set("origin", astral.OriginNetwork)

	_, err = op.RouteQuery(ctx, q, w)
	return err
}
