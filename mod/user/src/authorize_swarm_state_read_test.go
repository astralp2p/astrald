package user

import (
	"strings"
	"testing"

	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// readModule is a ready module whose caller may see the swarm and whose
// SwarmState, held in files, admits every entry of its own kinds and of the
// test kinds of kindModule. It holds entries.
func readModule(t *testing.T, files *memFiles, entries ...astral.Object) *Module {
	t.Helper()

	accept := func(swarmstate.View, astral.Object) swarmstate.Verdict { return swarmstate.Accept }
	mod := &Module{Deps: Deps{Auth: &recordingAuth{verdict: true}}, ready: make(chan struct{})}
	close(mod.ready)
	mod.kinds = mod.newSwarmKinds([]core.Module{&kindModule{}})
	mod.swarmState = swarmstate.New(files, mod.kinds.swarm, func(astral.Object) error { return nil }, accept)
	for _, e := range entries {
		if _, err := mod.swarmState.Add(nil, e); err != nil {
			t.Fatalf("add %v: %v", e, err)
		}
	}
	return mod
}

// requireEntry fails unless got is the entry with the ID want.
func requireEntry(t *testing.T, got astral.Object, want *astral.ObjectID) {
	t.Helper()
	if _, isErr := got.(astral.Error); isErr {
		t.Fatalf("answered %v; want entry %v", got, want)
	}
	if id := mustID(t, got); !id.IsEqual(want) {
		t.Fatalf("answered entry %v; want %v", id, want)
	}
}

// TestSwarmStateReadAsksSeeSwarm: a listing of /swarmstate or of a kind folder
// asks SeeSwarm for the whole swarm, and an entry file asks it for the entry
// its name names.
func TestSwarmStateReadAsksSeeSwarm(t *testing.T) {
	mod := readModule(t, newMemFiles())
	auth := mod.Auth.(*recordingAuth)
	actor := astral.GenerateIdentity()
	id := mustID(t, astral.NewString8("entry"))

	for _, tc := range []struct {
		path   string
		fileID *astral.ObjectID
		want   *astral.ObjectID
	}{
		{path: "/swarmstate"},
		{path: "/swarmstate/kind"},
		{path: "/swarmstate/kind/" + id.String(), fileID: id, want: id},
	} {
		if !mod.AuthorizeSwarmStateRead(nil, actor, tc.path, tc.fileID) {
			t.Fatalf("%v refused; want the SeeSwarm verdict", tc.path)
		}
		asked := auth.recorded()
		see, ok := asked[len(asked)-1].(*userapi.SeeSwarmAction)
		if !ok || !see.Actor().IsEqual(actor) || (see.EntryID == nil) != (tc.want == nil) || (tc.want != nil && !see.EntryID.IsEqual(tc.want)) {
			t.Fatalf("%v asked %v; want SeeSwarm of %v", tc.path, asked[len(asked)-1], tc.want)
		}
	}

	auth.verdict = false
	if mod.AuthorizeSwarmStateRead(nil, actor, "/swarmstate", nil) {
		t.Fatal("a listing SeeSwarm refuses was allowed")
	}
}

// TestSwarmStateReadRefusesWithoutAsking: an entry file whose ObjectID is not
// the ID in its name, a path that names no file, and every path outside
// /swarmstate are refused before SeeSwarm is asked.
func TestSwarmStateReadRefusesWithoutAsking(t *testing.T) {
	mod := readModule(t, newMemFiles())
	auth := mod.Auth.(*recordingAuth)
	actor := astral.GenerateIdentity()
	id := mustID(t, astral.NewString8("entry"))
	other := mustID(t, astral.NewString8("other"))
	file := "/swarmstate/kind/" + id.String()

	for _, tc := range []struct {
		path   string
		fileID *astral.ObjectID
	}{
		{path: file, fileID: other},
		{path: file},
		{path: "/swarmstate/kind/not-an-id", fileID: id},
		{path: "/swarmstate/kind/" + id.String() + "/deeper", fileID: id},
		{path: "/swarmstate/"},
		{path: "/swarmstate/kind/"},
		{path: "/swarmstatex"},
		{path: "/other"},
		{path: "/"},
		{path: ""},
	} {
		before := len(auth.recorded())
		if mod.AuthorizeSwarmStateRead(nil, actor, tc.path, tc.fileID) {
			t.Errorf("%q with %v allowed; want refused", tc.path, tc.fileID)
		}
		if len(auth.recorded()) != before {
			t.Errorf("%q with %v asked the auth module", tc.path, tc.fileID)
		}
	}
}

// TestExchangeMembershipIsMounted: the module serves the op under the name the
// astral-go client queries.
func TestExchangeMembershipIsMounted(t *testing.T) {
	mod := &Module{}
	if err := mod.router.AddStructPrefix(mod, "Op"); err != nil {
		t.Fatalf("mount: %v", err)
	}

	name, ok := strings.CutPrefix(userapi.OpExchangeMembership, usermod.ModuleName+".")
	if !ok || !mod.router.HasRoute(name) {
		t.Fatalf("no route %q in scope %q for %q", name, usermod.ModuleName, userapi.OpExchangeMembership)
	}
}
