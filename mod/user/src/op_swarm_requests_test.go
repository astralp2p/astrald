package user

import (
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestSwarmRequestsStreamsTriplesThenEos: the op answers the entry ID, the
// status and the stored request of each request, in insertion order, skips
// every other entry, and ends with eos.
func TestSwarmRequestsStreamsTriplesThenEos(t *testing.T) {
	filer, joiner := astral.GenerateIdentity(), astral.GenerateIdentity()

	open := &user.SignedContractRequest{ContractRequest: user.NewContractRequest(filer, joiner, nil), FiledBySig: validSig()}
	expiredBody := user.NewExpelRequest(filer, joiner)
	expiredBody.FiledAt = astral.Time(time.Now().Add(-2 * user.RequestTimeout))
	expiredBody.Timeout = user.RequestDeadline(expiredBody.FiledAt)
	expired := &user.SignedExpelRequest{ExpelRequest: expiredBody, FiledBySig: validSig()}
	now := astral.Now()
	fulfilled := &user.SignedJoinRequest{JoinRequest: &user.JoinRequest{
		Joiner: joiner, Carrier: filer, FiledAt: now, Timeout: user.RequestDeadline(now),
	}, CarrierSig: validSig()}
	result := nodeContract(astral.GenerateIdentity(), joiner)
	result.RequestID = mustID(t, fulfilled)
	answer := &user.SignedApproval{Approval: user.NewApproval(filer, mustID(t, open)), IssuerSig: validSig()}

	mod := readModule(t, newMemFiles(), open, answer, expired, fulfilled, result)
	caller := astral.GenerateIdentity()
	objs, err := routeOp(t, mod.OpSwarmRequests, query.New(caller, caller, user.OpSwarmRequests, nil), "", nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	want := []struct {
		request astral.Object
		status  user.RequestStatus
	}{{open, user.RequestOpen}, {expired, user.RequestExpired}, {fulfilled, user.RequestFulfilled}}
	if len(objs) != 3*len(want)+1 {
		t.Fatalf("answered %d objects (%v); want %d triples and eos", len(objs), objs, len(want))
	}
	for i, w := range want {
		id, status, request := objs[3*i], objs[3*i+1], objs[3*i+2]
		if got, ok := id.(*astral.ObjectID); !ok || !got.IsEqual(mustID(t, w.request)) {
			t.Errorf("request %d: ID %v; want %v", i, id, mustID(t, w.request))
		}
		if got, ok := status.(*user.RequestStatus); !ok || *got != w.status {
			t.Errorf("request %d: status %v; want %q", i, status, w.status)
		}
		requireEntry(t, request, mustID(t, w.request))
	}
	if _, ok := objs[len(objs)-1].(*astral.EOS); !ok {
		t.Fatalf("answered %v last; want eos", objs[len(objs)-1])
	}
}

// TestSwarmRequestsIsMounted: the module serves the op under the name the
// astral-go client queries.
func TestSwarmRequestsIsMounted(t *testing.T) {
	mod := &Module{}
	if err := mod.router.AddStructPrefix(mod, "Op"); err != nil {
		t.Fatalf("mount: %v", err)
	}

	name, ok := strings.CutPrefix(user.OpSwarmRequests, usermod.ModuleName+".")
	if !ok || !mod.router.HasRoute(name) {
		t.Fatalf("no route %q in scope %q for %q", name, usermod.ModuleName, user.OpSwarmRequests)
	}
}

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
