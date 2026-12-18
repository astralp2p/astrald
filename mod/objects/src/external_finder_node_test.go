package objects_test

import (
	"errors"
	"slices"
	"sync"
	"testing"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	objectscli "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// targetRecorder records the query string of every query a node routes to target, and blocks each
// of them, so no route is looked up for it.
type targetRecorder struct {
	target *astral.Identity

	mu      sync.Mutex
	queries []string
}

var errRecorded = errors.New("recorded and blocked")

func (r *targetRecorder) PreprocessQuery(m *core.QueryModifier) error {
	q := m.Query()
	if !q.Target.IsEqual(r.target) {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queries = append(r.queries, string(q.QueryString))
	return errRecorded
}

func (r *targetRecorder) routed() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.queries)
}

// TestExternalFinderQueriesLeaveThroughItsOwnNode: with two nodes in one process, the query
// that the objects module of the node started first sends to its external finder leaves
// through that node, and never through the node that started last.
func TestExternalFinderQueriesLeaveThroughItsOwnNode(t *testing.T) {
	first := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	last := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	// why a handler of its own: no contract grants objects.register_finder_action.
	token, err := first.Modules().Find(apphostmod.ModuleName).(apphostmod.Module).ProvisionApp(ctx, nil)
	if err != nil {
		t.Fatalf("provision the finder app: %v", err)
	}
	first.Modules().Find(authmod.ModuleName).(authmod.Module).Add(authmod.Func[*objectsapi.RegisterFinderAction](
		func(_ *astral.Context, a *objectsapi.RegisterFinderAction) bool {
			return a.Actor().IsEqual(token.Identity)
		}))
	finder := token.Identity
	if _, err = objectscli.New(first.Identity(), core.NewClientAs(first.Node, finder)).RegisterFinder(ctx, 0); err != nil {
		t.Fatalf("objects.register_finder as %v: %v", finder, err)
	}

	atFirst, atLast := &targetRecorder{target: finder}, &targetRecorder{target: finder}
	if err = first.AddQueryPreprocessor(atFirst); err != nil {
		t.Fatal(err)
	}
	if err = last.AddQueryPreprocessor(atLast); err != nil {
		t.Fatal(err)
	}

	objects := first.Modules().Find(objectsapi.ModuleName).(objectsmod.Module)
	providers, err := objects.Find(ctx, &astral.ObjectID{Size: 1})
	if err != nil {
		t.Fatalf("find on the first node: %v", err)
	}
	for range providers {
	}

	if got := atLast.routed(); len(got) != 0 {
		t.Fatalf("the node started last routed %q to the finder of the first node", got)
	}
	if got := atFirst.routed(); len(got) != 1 {
		t.Fatalf("the first node routed %q to its finder; want one objects.find", got)
	}
}
