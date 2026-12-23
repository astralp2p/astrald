package events

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/resources"
)

// note: guard bounds a wait on a channel so a regression fails instead of hanging.
const guard = 5 * time.Second

// note: identityNode is an astral.Node that only answers Identity.
type identityNode struct {
	astral.Node
	id *astral.Identity
}

func (n *identityNode) Identity() *astral.Identity { return n.id }

// note: receiveCall is one recorded objects.Module.Receive call.
type receiveCall struct {
	object astral.Object
	source *astral.Identity
}

// note: receiveRecorder is an objects.Module that only records Receive.
type receiveRecorder struct {
	objects.Module
	calls chan receiveCall
}

func (r *receiveRecorder) Receive(o astral.Object, source *astral.Identity) error {
	r.calls <- receiveCall{object: o, source: source}
	return nil
}

// note: yamlAssets is an assets.Assets whose LoadYAML returns a chosen error.
type yamlAssets struct {
	assets.Assets
	err    error
	loaded []string
}

func (a *yamlAssets) LoadYAML(name string, out interface{}) error {
	a.loaded = append(a.loaded, name)
	return a.err
}

// note: TestEmitReturnsEventAndForwardsItToObjects: Emit stamps the event with the node
// identity, a nonce and a timestamp, and hands the very same event to
// Objects.Receive with the node identity as its source.
func TestEmitReturnsEventAndForwardsItToObjects(t *testing.T) {
	id := astral.GenerateIdentity()
	rec := &receiveRecorder{calls: make(chan receiveCall, 1)}
	mod := &Module{
		Deps: Deps{Objects: rec},
		node: &identityNode{id: id},
	}
	data := astral.NewString8("x")

	before := time.Now()
	e := mod.Emit(data)
	after := time.Now()

	if e == nil {
		t.Fatal("Emit returned nil")
	}
	if !e.SourceID.IsEqual(id) {
		t.Errorf("SourceID = %v; want the node identity %v", e.SourceID, id)
	}
	if e.Data != data {
		t.Errorf("Data = %v; want the emitted object %v", e.Data, data)
	}
	if e.ID == 0 {
		t.Error("ID is zero; want a fresh nonce")
	}
	if ts := time.Time(e.Timestamp); ts.Before(before) || ts.After(after) {
		t.Errorf("Timestamp = %v; want within [%v, %v]", ts, before, after)
	}

	select {
	case call := <-rec.calls:
		if call.object != astral.Object(e) {
			t.Errorf("Receive got object %v; want the returned event %v", call.object, e)
		}
		if !call.source.IsEqual(id) {
			t.Errorf("Receive got source %v; want the node identity %v", call.source, id)
		}
	case <-time.After(guard):
		t.Fatal("Objects.Receive was not called")
	}
	select {
	case call := <-rec.calls:
		t.Errorf("Receive called a second time with %v", call.object)
	default:
	}
}

// note: TestEmitAssignsDistinctNonces: two events from one module never share an ID.
func TestEmitAssignsDistinctNonces(t *testing.T) {
	rec := &receiveRecorder{calls: make(chan receiveCall, 2)}
	mod := &Module{
		Deps: Deps{Objects: rec},
		node: &identityNode{id: astral.GenerateIdentity()},
	}

	a := mod.Emit(astral.NewString8("a"))
	b := mod.Emit(astral.NewString8("b"))

	if a.ID == b.ID {
		t.Errorf("two events share ID %v", a.ID)
	}
	for range 2 {
		select {
		case <-rec.calls:
		case <-time.After(guard):
			t.Fatal("Objects.Receive was not called for both events")
		}
	}
}

// note: TestLoaderLoadTreatsMissingConfigAsDefaults: a missing events config is the
// first-run case, so Load succeeds with the defaults, also when the error is wrapped.
func TestLoaderLoadTreatsMissingConfigAsDefaults(t *testing.T) {
	for name, loadErr := range map[string]error{
		"bare":    resources.ErrNotFound,
		"wrapped": fmt.Errorf("read events: %w", resources.ErrNotFound),
	} {
		t.Run(name, func(t *testing.T) {
			node := &identityNode{id: astral.GenerateIdentity()}
			logger := &log.Logger{}
			fa := &yamlAssets{err: loadErr}

			m, err := Loader{}.Load(node, fa, logger)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			mod, ok := m.(*Module)
			if !ok || mod == nil {
				t.Fatalf("Load returned %T; want *Module", m)
			}
			if mod.config != defaultConfig {
				t.Errorf("config = %+v; want %+v", mod.config, defaultConfig)
			}
			if mod.node != astral.Node(node) {
				t.Error("module does not hold the node it was loaded with")
			}
			if mod.log != logger {
				t.Error("module does not hold the logger it was loaded with")
			}
			if len(fa.loaded) != 1 || fa.loaded[0] != "events" {
				t.Errorf("LoadYAML names = %v; want [events]", fa.loaded)
			}
		})
	}
}

// note: TestLoaderLoadFailsOnConfigError: any config error other than not-found aborts Load.
func TestLoaderLoadFailsOnConfigError(t *testing.T) {
	bad := errors.New("bad yaml")

	m, err := Loader{}.Load(&identityNode{id: astral.GenerateIdentity()}, &yamlAssets{err: bad}, &log.Logger{})

	if !errors.Is(err, bad) {
		t.Fatalf("Load error = %v; want %v", err, bad)
	}
	if m != nil {
		t.Errorf("Load returned module %v with an error; want nil", m)
	}
}
