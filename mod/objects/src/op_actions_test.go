package objects

import (
	"errors"
	"reflect"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/objects"
)

// opAction is one op, a query that binds its required arguments, and the action it must ask with its nouns.
type opAction struct {
	name string
	op   func(*Module) any
	args string
	want authapi.Authorizable
}

func opActions(id *astral.ObjectID) []opAction {
	ref := id.String()
	return []opAction{
		{"objects.read", func(m *Module) any { return m.OpRead }, "?id=" + ref + "&repo=main", &objectsapi.ReadObjectAction{ObjectID: id, Repo: "main"}},
		{"objects.load", func(m *Module) any { return m.OpLoad }, "?id=" + ref + "&repo=main", &objectsapi.ReadObjectAction{ObjectID: id, Repo: "main"}},
		{"objects.probe", func(m *Module) any { return m.OpProbe }, "?id=" + ref + "&repo=main", &objectsapi.ReadObjectAction{ObjectID: id, Repo: "main"}},
		{"objects.contains", func(m *Module) any { return m.OpContains }, "?repo=main&id=" + ref, &objectsapi.SearchObjectAction{ObjectID: id, Repo: "main"}},
		{"objects.describe", func(m *Module) any { return m.OpDescribe }, "?id=" + ref, &objectsapi.SearchObjectAction{ObjectID: id}},
		{"objects.find", func(m *Module) any { return m.OpFind }, "?id=" + ref, &objectsapi.SearchObjectAction{ObjectID: id}},
		{"objects.search", func(m *Module) any { return m.OpSearch }, "?q=anything&repo=main", &objectsapi.SearchObjectAction{Repo: "main"}},
		{"objects.scan", func(m *Module) any { return m.OpScan }, "?repo=main", &objectsapi.SearchObjectAction{Repo: "main"}},
		{"objects.repositories", func(m *Module) any { return m.OpRepositories }, "", &objectsapi.ListRepositoriesAction{}},
		{"objects.create", func(m *Module) any { return m.OpCreate }, "?repo=local", &objectsapi.StoreObjectAction{Repo: "local"}},
		{"objects.store", func(m *Module) any { return m.OpStore }, "?repo=local", &objectsapi.StoreObjectAction{Repo: "local"}},
		{"objects.delete", func(m *Module) any { return m.OpDelete }, "?repo=local&id=" + ref, &objectsapi.DeleteObjectAction{ObjectID: id, Repo: "local"}},
		{"objects.purge", func(m *Module) any { return m.OpPurge }, "?repo=local", &objectsapi.DeleteObjectAction{Repo: "local"}},
		{"objects.new_mem", func(m *Module) any { return m.OpNewMem }, "?name=scratch&size=1M", &objectsapi.ManageRepositoryAction{Repo: "scratch"}},
		{"objects.remove_repository", func(m *Module) any { return m.OpRemoveRepository }, "?name=local", &objectsapi.ManageRepositoryAction{Repo: "local"}},
		{"objects.blueprints", func(m *Module) any { return m.OpBlueprints }, "", &objectsapi.ReadBlueprintAction{}},
		{"objects.get_blueprint", func(m *Module) any { return m.OpGetBlueprint }, "?type=" + (&astral.Blob{}).ObjectType(), &objectsapi.ReadBlueprintAction{Type: astral.String8((&astral.Blob{}).ObjectType())}},
		{"objects.register_blueprint", func(m *Module) any { return m.OpRegisterBlueprint }, "", &objectsapi.RegisterBlueprintAction{}},
		{"objects.register_describer", func(m *Module) any { return m.OpRegisterDescriber }, "", &objectsapi.RegisterDescriberAction{}},
		{"objects.register_finder", func(m *Module) any { return m.OpRegisterFinder }, "", &objectsapi.RegisterFinderAction{}},
		{"objects.register_searcher", func(m *Module) any { return m.OpRegisterSearcher }, "", &objectsapi.RegisterSearcherAction{}},
	}
}

// sameNouns reports whether got is of the type of want and carries its fields, the check aside.
func sameNouns(got, want authapi.Authorizable) bool {
	g, w := reflect.ValueOf(got).Elem(), reflect.ValueOf(want).Elem()
	if g.Type() != w.Type() {
		return false
	}
	for i := range g.NumField() {
		if g.Type().Field(i).Name != "Check" && !reflect.DeepEqual(g.Field(i).Interface(), w.Field(i).Interface()) {
			return false
		}
	}
	return true
}

// TestEveryOpAsksItsActionFirst: each op asks one action, for the caller, with the nouns of its arguments, and a
// refusal ends it. The module is a bare struct, so an op that reached past the refusal would panic on a nil field.
func TestEveryOpAsksItsActionFirst(t *testing.T) {
	id := &astral.ObjectID{Size: 40, Hash: [32]byte{1, 2, 3}}
	caller := astral.GenerateIdentity()

	for _, op := range opActions(id) {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority}}
			w := newRecordingWriter()

			err := route(t, op.op(mod), caller, op.name+op.args, w)

			// note: objects.read streams raw bytes, so it refuses by rejecting the query.
			if op.name == "objects.read" {
				var rejected *astral.ErrRejected
				if !errors.As(err, &rejected) || w.written() != 0 {
					t.Fatalf("got err %v and %d bytes; want a rejection and no bytes", err, w.written())
				}
			} else {
				if err != nil {
					t.Fatalf("route: %v", err)
				}
				if got, want := w.refusal(t), authapi.ErrNotPermitted.Error(); got != want {
					t.Fatalf("answered %q; want %q", got, want)
				}
			}

			actions := authority.recorded()
			switch {
			case len(actions) != 1:
				t.Fatalf("made %d authorization calls; want 1", len(actions))
			case !actions[0].Actor().IsEqual(caller):
				t.Fatalf("asked for %v; want the caller %v", actions[0].Actor(), caller)
			case !sameNouns(actions[0], op.want):
				t.Fatalf("asked %#v; want %#v", actions[0], op.want)
			}
		})
	}
}

// TestEchoAndPushAskNothing: objects.echo touches no repository and objects.push leaves each object to its receiver,
// so a caller holding nothing is answered and the authority is not asked.
func TestEchoAndPushAskNothing(t *testing.T) {
	for name, op := range map[string]func(*Module) any{
		"objects.echo": func(m *Module) any { return m.OpEcho },
		"objects.push": func(m *Module) any { return m.OpPush },
	} {
		t.Run(name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority}}

			if err := route(t, op(mod), astral.GenerateIdentity(), name, newRecordingWriter()); err != nil {
				t.Fatalf("refused: %v", err)
			}
			if n := len(authority.recorded()); n != 0 {
				t.Fatalf("made %d authorization calls; want none", n)
			}
		})
	}
}

// TestAGrantedCallerIsAnswered covers the granted path once: objects.blueprints reads no repository, so a bare
// module answers it in full.
func TestAGrantedCallerIsAnswered(t *testing.T) {
	mod := &Module{Deps: Deps{Auth: &recordingAuth{verdict: true}}}
	w := newRecordingWriter()

	if err := route(t, mod.OpBlueprints, astral.GenerateIdentity(), "objects.blueprints", w); err != nil {
		t.Fatalf("granted caller was refused: %v", err)
	}

	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("objects.blueprints did not finish answering a granted caller")
	}
	if w.written() == 0 {
		t.Fatal("objects.blueprints wrote nothing to a granted caller")
	}
}

// TestRegisterProviderOpsRefuseTheNodeAndNetworkOrigin: a network-origin caller is rejected before the authority is
// asked, and the node passes the action but the op still refuses it as the caller.
func TestRegisterProviderOpsRefuseTheNodeAndNetworkOrigin(t *testing.T) {
	for _, op := range []struct {
		name  string
		fn    func(*Module) any
		count func(*Module) int
	}{
		{"objects.register_describer", func(m *Module) any { return m.OpRegisterDescriber }, func(m *Module) int { return m.describers.Count() }},
		{"objects.register_finder", func(m *Module) any { return m.OpRegisterFinder }, func(m *Module) int { return m.finders.Count() }},
		{"objects.register_searcher", func(m *Module) any { return m.OpRegisterSearcher }, func(m *Module) int { return m.searchers.Count() }},
	} {
		t.Run(op.name+"/network", func(t *testing.T) {
			authority := &recordingAuth{verdict: true}
			mod := &Module{Deps: Deps{Auth: authority}, node: testNode{id: astral.GenerateIdentity()}}
			w := newRecordingWriter()

			caller := astral.GenerateIdentity()
			if err := routeFrom(t, op.fn(mod), caller, astral.OriginNetwork, op.name, w); err != nil {
				t.Fatalf("route: %v", err)
			}

			if got, want := w.refusal(t), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}
			if n := len(authority.recorded()); n != 0 {
				t.Fatalf("made %d authorization calls for a network caller; want none", n)
			}
			if n := op.count(mod); n != 0 {
				t.Fatalf("%d registrations exist after a network caller; want none", n)
			}
		})

		t.Run(op.name+"/node", func(t *testing.T) {
			authority := &recordingAuth{verdict: true}
			node := astral.GenerateIdentity()
			mod := &Module{Deps: Deps{Auth: authority}, node: testNode{id: node}}
			w := newRecordingWriter()

			if err := routeFrom(t, op.fn(mod), node, "", op.name, w); err != nil {
				t.Fatalf("route: %v", err)
			}

			if got, want := w.refusal(t), objects.ErrExternalRegistrationSelf.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}
			if n := op.count(mod); n != 0 {
				t.Fatalf("%d registrations exist after the node was refused; want none", n)
			}
		})
	}
}

// TestRegisterBlueprintRefusesNetworkOrigin: a network-origin caller is rejected before the authority is asked, even
// when it would be granted.
func TestRegisterBlueprintRefusesNetworkOrigin(t *testing.T) {
	authority := &recordingAuth{verdict: true}
	mod := &Module{Deps: Deps{Auth: authority}}
	w := newRecordingWriter()

	if err := routeFrom(t, mod.OpRegisterBlueprint, astral.GenerateIdentity(), astral.OriginNetwork, "objects.register_blueprint", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	if got, want := w.refusal(t), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if n := len(authority.recorded()); n != 0 {
		t.Fatalf("made %d authorization calls for a network caller; want none", n)
	}
}
