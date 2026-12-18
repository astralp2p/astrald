package mcp

import (
	"io"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/mcp"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
)

// manageAgentOp is an mcp credential op and a query that binds its required arguments.
type manageAgentOp struct {
	name string
	op   func(*Module) any
	args string
}

func manageAgentOps() []manageAgentOp {
	return []manageAgentOp{
		{"mcp.create_agent", func(m *Module) any { return m.OpCreateAgent }, "?alias=scout"},
		{"mcp.list_agents", func(m *Module) any { return m.OpListAgents }, ""},
		{"mcp.delete_agent", func(m *Module) any { return m.OpDeleteAgent }, "?identity=scout"},
	}
}

// note: the module is a bare struct, so an op that reached past its check would panic on a nil field.
func TestManageAgentRefusesCallerWithoutClauses(t *testing.T) {
	caller := astral.GenerateIdentity()

	for _, op := range manageAgentOps() {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority, Dir: &seeAgentDir{id: astral.GenerateIdentity()}}}
			w := newRecordingWriter()

			err := route(t, op.op(mod), caller, op.name+op.args, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), auth.ErrNotPermitted.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}

			checkManageAgentAsked(t, op.name, authority, caller)
		})
	}
}

// TestManageAgentListsAgentsToAuthorizedCaller: the check refuses only what
// the authority refuses. An authorized caller receives the stream.
func TestManageAgentListsAgentsToAuthorizedCaller(t *testing.T) {
	mod, _ := testAgentModule(t)
	authority := &recordingAuth{verdict: true}
	mod.Auth = authority
	caller := astral.GenerateIdentity()

	if err := mod.db.CreateAgent(&dbAgent{Identity: astral.GenerateIdentity(), Token: "token-a"}); err != nil {
		t.Fatalf("create agent: %v", err)
	}

	w := newRecordingWriter()
	if err := route(t, mod.OpListAgents, caller, "mcp.list_agents", w); err != nil {
		t.Fatalf("mcp.list_agents refused an authorized caller: %v", err)
	}

	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("mcp.list_agents never closed the caller's connection")
	}

	if w.written() == 0 {
		t.Fatal("mcp.list_agents answered an authorized caller nothing")
	}

	checkManageAgentAsked(t, "mcp.list_agents", authority, caller)
}

// TestManageAgentKeepsNetworkRefusal: every agent-credential op refuses a
// query off a link whatever the authority answers.
func TestManageAgentKeepsNetworkRefusal(t *testing.T) {
	for _, op := range manageAgentOps() {
		t.Run(op.name, func(t *testing.T) {
			mod, _ := testAgentModule(t)
			mod.Auth = &recordingAuth{verdict: true}
			w := newRecordingWriter()

			err := routeManageAgentFromNetwork(t, op.op(mod), astral.GenerateIdentity(), op.name+op.args, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}
		})
	}
}

// checkManageAgentAsked asserts exactly one authorization call, naming mcp.ManageAgentAction with the query's caller as the actor.
func checkManageAgentAsked(t *testing.T, name string, authority *recordingAuth, caller *astral.Identity) {
	t.Helper()

	actions := authority.recorded()
	if len(actions) != 1 {
		t.Fatalf("%s made %d authorization calls; want exactly 1", name, len(actions))
	}

	action, ok := actions[0].(*mcp.ManageAgentAction)
	if !ok {
		t.Fatalf("%s named %q; want %q", name, actions[0].ObjectType(), (&mcp.ManageAgentAction{}).ObjectType())
	}

	if !action.Actor().IsEqual(caller) {
		t.Fatalf("%s named actor %v; want the caller %v", name, action.Actor(), caller)
	}
}

// routeManageAgentFromNetwork dispatches one query stamped as arriving over a
// link, the way mod/nodes stamps one, and returns the router's verdict.
func routeManageAgentFromNetwork(t *testing.T, fn any, caller *astral.Identity, queryString string, w io.WriteCloser) error {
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
