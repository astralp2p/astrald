package user

import (
	"strings"
	"testing"
	"time"

	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// TestSwarmRequestsStreamsTriplesThenEos: the op answers the entry ID, the
// status and the stored request of each request, in insertion order, skips
// every other entry, and ends with eos.
func TestSwarmRequestsStreamsTriplesThenEos(t *testing.T) {
	filer, joiner := astral.GenerateIdentity(), astral.GenerateIdentity()

	open := &userapi.SignedContractRequest{ContractRequest: userapi.NewContractRequest(filer, joiner, nil), FiledBySig: validSig()}
	expiredBody := userapi.NewExpelRequest(filer, joiner)
	expiredBody.FiledAt = astral.Time(time.Now().Add(-2 * userapi.RequestTimeout))
	expiredBody.Timeout = userapi.RequestDeadline(expiredBody.FiledAt)
	expired := &userapi.SignedExpelRequest{ExpelRequest: expiredBody, FiledBySig: validSig()}
	now := astral.Now()
	fulfilled := &userapi.SignedJoinRequest{JoinRequest: &userapi.JoinRequest{
		Joiner: joiner, Carrier: filer, FiledAt: now, Timeout: userapi.RequestDeadline(now),
	}, CarrierSig: validSig()}
	result := nodeContract(astral.GenerateIdentity(), joiner)
	result.RequestID = mustID(t, fulfilled)
	answer := &userapi.SignedApproval{Approval: userapi.NewApproval(filer, mustID(t, open)), IssuerSig: validSig()}

	mod := readModule(t, newMemFiles(), open, answer, expired, fulfilled, result)
	caller := astral.GenerateIdentity()
	objs, err := routeOp(t, mod.OpSwarmRequests, query.New(caller, caller, userapi.OpSwarmRequests, nil), "", nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	want := []struct {
		request astral.Object
		status  userapi.RequestStatus
	}{{open, userapi.RequestOpen}, {expired, userapi.RequestExpired}, {fulfilled, userapi.RequestFulfilled}}
	if len(objs) != 3*len(want)+1 {
		t.Fatalf("answered %d objects (%v); want %d triples and eos", len(objs), objs, len(want))
	}
	for i, w := range want {
		id, status, request := objs[3*i], objs[3*i+1], objs[3*i+2]
		if got, ok := id.(*astral.ObjectID); !ok || !got.IsEqual(mustID(t, w.request)) {
			t.Errorf("request %d: ID %v; want %v", i, id, mustID(t, w.request))
		}
		if got, ok := status.(*userapi.RequestStatus); !ok || *got != w.status {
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

	name, ok := strings.CutPrefix(userapi.OpSwarmRequests, usermod.ModuleName+".")
	if !ok || !mod.router.HasRoute(name) {
		t.Fatalf("no route %q in scope %q for %q", name, usermod.ModuleName, userapi.OpSwarmRequests)
	}
}
