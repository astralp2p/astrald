package user

import (
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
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
	mod.kinds = mod.newSwarmKinds([]core.Module{&kindModule{user: mod}})
	mod.swarmState = swarmstate.New(files, mod.kinds.swarm, func(astral.Object) error { return nil }, accept)
	for _, e := range entries {
		if _, err := mod.swarmState.Add(nil, e); err != nil {
			t.Fatalf("add %v: %v", e, err)
		}
	}
	return mod
}

// readEntry asks mod for the entry with the ID and returns the answers.
func readEntry(t *testing.T, mod *Module, id *astral.ObjectID) []astral.Object {
	t.Helper()

	caller := astral.GenerateIdentity()
	q := query.New(caller, caller, user.OpReadSwarmStateEntry+"?id="+id.String(), nil)
	objs, err := routeOp(t, mod.OpReadSwarmStateEntry, q, "", nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// readBatch sends ids to mod in batch mode, ended by eos, and returns the
// answers once the op has returned.
func readBatch(t *testing.T, mod *Module, ids ...*astral.ObjectID) []astral.Object {
	t.Helper()

	op, err := routing.NewOp(mod.OpReadSwarmStateEntry)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	reports := make(chan *routing.Report, 1)
	op.LogFunc = func(r *routing.Report) { reports <- r }

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	caller := astral.GenerateIdentity()
	w := &answerWriter{}
	requester, err := op.RouteQuery(ctx, astral.Launch(query.New(caller, caller, user.OpReadSwarmStateEntry, nil)), w)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	send := channel.NewSender(requester)
	for _, id := range ids {
		if err := send.Send(id); err != nil {
			t.Fatalf("send %v: %v", id, err)
		}
	}
	if err := send.Send(&astral.EOS{}); err != nil {
		t.Fatalf("send eos: %v", err)
	}
	requester.Close()

	select {
	case <-reports:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never returned")
	}
	return w.objects(t)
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

// requireNotFound fails unless got is ErrEntryNotFound.
func requireNotFound(t *testing.T, got astral.Object) {
	t.Helper()
	e, ok := got.(astral.Error)
	if !ok || e.Error() != ErrEntryNotFound.Error() {
		t.Fatalf("answered %v; want %q", got, ErrEntryNotFound)
	}
}

func TestReadEntryServesStoredObject(t *testing.T) {
	entry := newKindRequest(astral.GenerateIdentity())
	mod := readModule(t, newMemFiles(), entry)

	objs := readEntry(t, mod, mustID(t, entry))

	if len(objs) != 1 {
		t.Fatalf("answered %d objects (%v); want the entry alone", len(objs), objs)
	}
	requireEntry(t, objs[0], mustID(t, entry))
}

// TestReadAuthorizesTheEntryItReads: the op asks SeeSwarm for the entry with
// the ID it reads.
func TestReadAuthorizesTheEntryItReads(t *testing.T) {
	entry := newKindRequest(astral.GenerateIdentity())
	mod := readModule(t, newMemFiles(), entry)

	readEntry(t, mod, mustID(t, entry))

	asked := mod.Auth.(*recordingAuth).recorded()
	see, ok := asked[len(asked)-1].(*user.SeeSwarmAction)
	if !ok || !see.EntryID.IsEqual(mustID(t, entry)) {
		t.Fatalf("authorized %v; want SeeSwarm of the entry", asked)
	}
}

// TestReadUnknownIDReportsNotFound covers an ID nobody stored and an ID whose
// file holds an entry the store has not checked: neither is served.
func TestReadUnknownIDReportsNotFound(t *testing.T) {
	files := newMemFiles()
	mod := readModule(t, files)
	unchecked := files.put(t, astral.NewString8("written past Add"))

	for _, id := range []*astral.ObjectID{mustID(t, astral.NewString8("never stored")), unchecked} {
		objs := readEntry(t, mod, id)
		if len(objs) != 1 {
			t.Fatalf("answered %d objects (%v) for %v; want one error", len(objs), objs, id)
		}
		requireNotFound(t, objs[0])
	}
}

// TestReadBatchStreamsRequestedIDsOnly: the batch answers the requested IDs
// in their order, one answer each, an error for a missing one, then eos; an
// entry nobody asked for is not sent.
func TestReadBatchStreamsRequestedIDsOnly(t *testing.T) {
	a, b, c := newKindRequest(astral.GenerateIdentity()), newKindRequest(astral.GenerateIdentity()), newKindRequest(astral.GenerateIdentity())
	mod := readModule(t, newMemFiles(), a, b, c)
	missing := mustID(t, astral.NewString8("missing"))

	objs := readBatch(t, mod, mustID(t, c), missing, mustID(t, a))

	if len(objs) != 4 {
		t.Fatalf("answered %d objects (%v); want c, an error, a and eos", len(objs), objs)
	}
	requireEntry(t, objs[0], mustID(t, c))
	requireNotFound(t, objs[1])
	requireEntry(t, objs[2], mustID(t, a))
	if _, ok := objs[3].(*astral.EOS); !ok {
		t.Fatalf("answered %v last; want eos", objs[3])
	}
}

// TestReadSwarmStateEntryIsMounted: the module serves the op under the name
// the astral-go client queries.
func TestReadSwarmStateEntryIsMounted(t *testing.T) {
	mod := &Module{}
	if err := mod.router.AddStructPrefix(mod, "Op"); err != nil {
		t.Fatalf("mount: %v", err)
	}

	name, ok := strings.CutPrefix(user.OpReadSwarmStateEntry, usermod.ModuleName+".")
	if !ok || !mod.router.HasRoute(name) {
		t.Fatalf("no route %q in scope %q for %q", name, usermod.ModuleName, user.OpReadSwarmStateEntry)
	}
}
