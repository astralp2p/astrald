package tree

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	treeapi "github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
)

// readOp is a tree read and a query that binds its required arguments.
type readOp struct {
	name string
	op   func(*Module) any
	args string
}

func readOps() []readOp {
	return []readOp{
		{"tree.get", func(m *Module) any { return m.OpGet }, "?path=/"},
		{"tree.list", func(m *Module) any { return m.OpList }, "?path=/"},
	}
}

// note: the module is a bare struct with no mounts, so an op that walked a path past its check would panic on the nil root.
func TestReadRefusesCallerWithoutPermits(t *testing.T) {
	caller := astral.GenerateIdentity()

	for _, op := range readOps() {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority}}
			w := newRecordingWriter()

			err := route(t, op.op(mod), caller, op.name+op.args, w)

			if err != nil {
				t.Fatalf("%s: route: %v", op.name, err)
			}
			if got, want := w.refusal(t), auth.ErrNotPermitted.Error(); got != want {
				t.Fatalf("%s answered %q to a caller holding no permits; want %q", op.name, got, want)
			}

			actions := authority.recorded()
			if len(actions) != 1 {
				t.Fatalf("%s made %d authorization calls; want exactly 1", op.name, len(actions))
			}

			action, ok := actions[0].(*treeapi.ReadAction)
			if !ok {
				t.Fatalf("%s named %q; want %q", op.name, actions[0].ObjectType(), (&treeapi.ReadAction{}).ObjectType())
			}
			if string(action.Path) != "/" {
				t.Fatalf("%s named path %q; want /", op.name, action.Path)
			}

			if !action.Actor().IsEqual(caller) {
				t.Fatalf("%s named actor %v; want the caller %v", op.name, action.Actor(), caller)
			}
		})
	}
}

// readLeaf is a treeapi.Node holding one value and no subnodes.
//
// note: the embedded nil interface panics on any other method, so the allowed
// path reaches only Get and Sub.
type readLeaf struct {
	treeapi.Node
	value astral.Object
}

func (n *readLeaf) Get(*astral.Context, bool) (<-chan astral.Object, error) {
	out := make(chan astral.Object, 1)
	out <- n.value
	close(out)
	return out, nil
}

func (n *readLeaf) Sub(*astral.Context) (map[string]treeapi.Node, error) {
	return map[string]treeapi.Node{}, nil
}

func TestReadAnswersHolder(t *testing.T) {
	for _, op := range readOps() {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: true}
			mod := &Module{Deps: Deps{Auth: authority}}
			mod.mounts.Set("/", &readLeaf{value: astral.NewString8("v")})
			w := newRecordingWriter()

			if err := route(t, op.op(mod), astral.GenerateIdentity(), op.name+op.args, w); err != nil {
				t.Fatalf("%s refused a caller holding the action: %v", op.name, err)
			}

			select {
			case <-w.closed:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s did not finish for a caller holding the action", op.name)
			}

			if w.written() == 0 {
				t.Fatalf("%s wrote nothing to a caller holding the action", op.name)
			}

			if n := len(authority.recorded()); n != 1 {
				t.Fatalf("%s made %d authorization calls; want exactly 1", op.name, n)
			}
		})
	}
}
