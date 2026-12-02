package user

import (
	"testing"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/lib/policyconf"
	"github.com/astralp2p/astrald/mod/scheduler"
)

// requestMembershipModule is a node claimed by issuer with a ban store, an
// auth module that records indexed contracts, a store that keeps objects and a
// scheduler that records tasks. The join policy is the zero-value config,
// reject_all.
type requestMembershipModule struct {
	mod     *Module
	auth    *indexAuth
	objects *memObjects
	tasks   chan scheduler.Task
}

func newRequestMembershipModule(t *testing.T, issuer *astral.Identity) *requestMembershipModule {
	t.Helper()

	m := &requestMembershipModule{
		mod:     claimedModule(t, issuer),
		auth:    &indexAuth{},
		objects: &memObjects{},
		tasks:   make(chan scheduler.Task, 1),
	}
	m.mod.Deps = Deps{Auth: m.auth, Objects: m.objects, Scheduler: &recordingScheduler{tasks: m.tasks}}
	m.mod.db = testDB(t)
	m.mod.log = log.New(nil)
	return m
}

// requestMembership routes one user.request_membership query from caller to
// mod and answers the refusal text of its single error.
func requestMembership(t *testing.T, mod *Module, caller *astral.Identity) string {
	t.Helper()

	objs, err := routeOp(t, mod.OpRequestMembership, query.New(caller, astral.GenerateIdentity(), user.OpRequestMembership, nil), "", nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return acceptMembershipRefusal(t, objs)
}

// TestRequestMembershipRefusesAnUnclaimedNode: a node without an active
// contract has no swarm to admit into and answers user.ErrNoActiveContract.
func TestRequestMembershipRefusesAnUnclaimedNode(t *testing.T) {
	mod := claimedModule(t, nil)

	if got, want := requestMembership(t, mod, astral.GenerateIdentity()), user.ErrNoActiveContract.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
}

// TestRequestMembershipDeclinesUnderRejectAll: the zero-value join policy
// answers every requester user.ErrRequestDeclined.
func TestRequestMembershipDeclinesUnderRejectAll(t *testing.T) {
	m := newRequestMembershipModule(t, astral.GenerateIdentity())

	if got, want := requestMembership(t, m.mod, astral.GenerateIdentity()), user.ErrRequestDeclined.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
}

// TestRequestMembershipDeclinesAnUnresolvedDelegate: a join policy delegate
// whose identity the directory cannot resolve decides nothing, so the requester
// is answered user.ErrRequestDeclined.
func TestRequestMembershipDeclinesAnUnresolvedDelegate(t *testing.T) {
	m := newRequestMembershipModule(t, astral.GenerateIdentity())
	m.mod.Dir = &namedDir{}
	m.mod.file.Policies.SwarmJoin = policyconf.Setting{Delegate: &policyconf.DelegateSetting{Identity: "cp", Operation: "cp.approve_join"}}

	if got, want := requestMembership(t, m.mod, astral.GenerateIdentity()), user.ErrRequestDeclined.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
}

// TestRequestMembershipRefusesABannedCaller: under accept_all, a requester the
// issuer banned is answered the user.ErrExpelled text, and no contract is
// indexed, stored or followed by a sync task.
func TestRequestMembershipRefusesABannedCaller(t *testing.T) {
	issuer := astral.GenerateIdentity()
	caller := astral.GenerateIdentity()
	m := newRequestMembershipModule(t, issuer)
	m.mod.file.Policies.SwarmJoin = policyconf.Setting{Mode: policyconf.AcceptAll}
	if err := m.mod.db.StoreExpulsion(sampleSigned(issuer, caller)); err != nil {
		t.Fatalf("store ban: %v", err)
	}

	if got, want := requestMembership(t, m.mod, caller), user.ErrExpelled.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if n := len(m.auth.received()); n != 0 {
		t.Fatalf("%d contracts indexed; want none", n)
	}
	if n := len(m.objects.objects()); n != 0 {
		t.Fatalf("%d objects stored; want none", n)
	}
	if n := len(m.tasks); n != 0 {
		t.Fatalf("%d tasks scheduled; want none", n)
	}
}
