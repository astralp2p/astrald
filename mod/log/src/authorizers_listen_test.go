package log

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	logapi "github.com/astralp2p/astral-go/api/log"
	"github.com/astralp2p/astral-go/astral"
)

// listenOp is a log op and a query that binds its required arguments.
type listenOp struct {
	name string
	op   func(*Module) any
	args string
}

func listenOps() []listenOp {
	return []listenOp{
		{"log.listen", func(m *Module) any { return m.OpListen }, ""},
	}
}

// note: the module is a bare struct with no logger, so an op that reached AddLogger past its check would panic.
// note: the allowed path is startListen in op_listen_test.go.
func TestListenRefusesCallerWithoutClauses(t *testing.T) {
	caller := astral.GenerateIdentity()

	for _, op := range listenOps() {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority}}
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

			action, ok := actions[0].(*logapi.ListenAction)
			if !ok {
				t.Fatalf("%s named %q; want %q", op.name, actions[0].ObjectType(), (&logapi.ListenAction{}).ObjectType())
			}

			if !action.Actor().IsEqual(caller) {
				t.Fatalf("%s named actor %v; want the caller %v", op.name, action.Actor(), caller)
			}
		})
	}
}
