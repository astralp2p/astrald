package shell

import (
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
)

// note: opSpecResult is what a shell.spec query answered: the spec names in
// the order sent, and whether an EOS ended the stream.
type opSpecResult struct {
	names []string
	eos   bool
	err   error
}

// note: opSpecQuery routes shell.spec with args through the scopes of mod and
// receives the answer until EOS.
func opSpecQuery(t *testing.T, mod *Module, args map[string]string) opSpecResult {
	t.Helper()

	q := astral.Launch(query.New(astral.GenerateIdentity(), mod.node.Identity(), "shell.spec", args))

	conn, err := query.RouteInFlight(astral.NewContext(nil), mod.scopes, q)
	if err != nil {
		t.Fatalf("shell.spec = %v, want accepted", err)
	}
	defer conn.Close()

	done := make(chan opSpecResult, 1)
	go func() {
		var res opSpecResult
		ch := channel.New(conn)
		for {
			obj, err := ch.Receive()
			if err != nil {
				res.err = err
				break
			}
			if _, ok := obj.(*astral.EOS); ok {
				res.eos = true
				break
			}
			spec, ok := obj.(*routing.OpSpec)
			if !ok {
				t.Errorf("received %T, want *routing.OpSpec or *astral.EOS", obj)
				break
			}
			res.names = append(res.names, spec.Name.String())
		}
		done <- res
	}()

	select {
	case res := <-done:
		return res
	case <-time.After(2 * time.Second):
		t.Fatal("shell.spec did not end within 2s")
		return opSpecResult{}
	}
}

func opSpecCheck(t *testing.T, res opSpecResult, want []string) {
	t.Helper()

	if res.err != nil || !res.eos {
		t.Fatalf("stream ended with eos=%v, err=%v; want EOS", res.eos, res.err)
	}
	if !slices.Equal(res.names, want) {
		t.Fatalf("specs = %q, want %q", res.names, want)
	}
}

// note: a second scope makes the order depend on the sort, not on the order
// the scopes are stored in.
func TestOpSpecListsEverySpecInNameOrder(t *testing.T) {
	mod := loaderLoadModule(t, nil)
	probe, err := routing.NewOp(opProbe)
	if err != nil {
		t.Fatal(err)
	}
	if err := mod.scopes.AddScopedOp("aux", "probe", probe); err != nil {
		t.Fatal(err)
	}

	opSpecCheck(t, opSpecQuery(t, mod, nil), []string{"aux.probe", "shell.shell", "shell.spec"})
}

func TestOpSpecFiltersByScopedName(t *testing.T) {
	opSpecCheck(t, opSpecQuery(t, loaderLoadModule(t, nil), map[string]string{"op": "shell.spec"}), []string{"shell.spec"})
}

// note: the filter compares scope-prefixed names, so an unscoped name matches
// no spec.
func TestOpSpecUnscopedNameMatchesNothing(t *testing.T) {
	opSpecCheck(t, opSpecQuery(t, loaderLoadModule(t, nil), map[string]string{"op": "spec"}), nil)
}
