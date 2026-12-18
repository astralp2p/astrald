package mcp

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/mcp"
	"github.com/astralp2p/astral-go/astral"
)

// seeAgentOp is an mcp read and a query that binds its required arguments.
type seeAgentOp struct {
	name string
	op   func(*Module) any
	args string
}

func seeAgentOps(agentID *astral.Identity) []seeAgentOp {
	return []seeAgentOp{
		{"mcp.agent", func(m *Module) any { return m.OpAgent }, "?identity=" + agentID.String()},
	}
}

// note: the module is a bare struct with no database, so an op that reached past its check would panic on a nil field.
func TestSeeAgentRefusesCallerWithoutClauses(t *testing.T) {
	caller, agentID := astral.GenerateIdentity(), astral.GenerateIdentity()

	for _, op := range seeAgentOps(agentID) {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority, Dir: &seeAgentDir{id: agentID}}}
			w := newRecordingWriter()

			err := route(t, op.op(mod), caller, op.name+op.args, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), auth.ErrNotPermitted.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}

			actions := authority.recorded()
			if len(actions) != 1 {
				t.Fatalf("%s made %d authorization calls; want exactly 1", op.name, len(actions))
			}

			action, ok := actions[0].(*mcp.SeeAgentAction)
			if !ok {
				t.Fatalf("%s named %q; want %q", op.name, actions[0].ObjectType(), (&mcp.SeeAgentAction{}).ObjectType())
			}
			if !action.AgentID.IsEqual(agentID) {
				t.Fatalf("%s named agent %v; want %v", op.name, action.AgentID, agentID)
			}

			if !action.Actor().IsEqual(caller) {
				t.Fatalf("%s named actor %v; want the caller %v", op.name, action.Actor(), caller)
			}
		})
	}
}
