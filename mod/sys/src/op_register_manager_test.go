package sys

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/sys"
)

var errProvisionRefused = errors.New("provision refused")

// registerManager routes sys.register_manager with req and returns the
// caller's end of the connection.
func registerManager(t *testing.T, mod *Module, req *sysapi.RegisterManagerRequest) *recordingWriter {
	t.Helper()
	return routeSending(t, mod.OpRegisterManager, localQuery(sysapi.MethodRegisterManager), req)
}

// TestRegisterManagerProvisionsWithoutBindings: a fresh node provisions the
// manager from a request that binds no policy, records the appointment and
// answers the manager's token.
func TestRegisterManagerProvisionsWithoutBindings(t *testing.T) {
	mod, apps, _ := freshModule()
	ctx := astral.NewContext(nil)

	w := registerManager(t, mod, &sysapi.RegisterManagerRequest{Name: "control-plane"})

	token, ok := w.answer(t).(*apphost.AccessToken)
	if !ok {
		t.Fatal("answer is not an access token")
	}
	if manager := mod.Manager(); !manager.IsEqual(token.Identity) {
		t.Fatalf("manager = %v; want the token's identity %v", manager, token.Identity)
	}
	if got := mod.NodeState(ctx); got != user.StateUnclaimed {
		t.Fatalf("state = %v; want unclaimed", got)
	}
	if n := apps.issued(); n != 1 {
		t.Fatalf("issued %d tokens; want one", n)
	}
}

// TestRegisterManagerProvisionsFromContractPermitsOnly: the manager's one
// permit list is the ContractPermits of the request, passed on as sent with
// sudo allowed.
func TestRegisterManagerProvisionsFromContractPermitsOnly(t *testing.T) {
	mod, apps, _ := freshModule()
	permits := []*auth.Permit{
		{Action: "mod.auth.admin_network_action", Delegation: 1},
		{Action: "mod.auth.sudo_action"},
	}

	w := registerManager(t, mod, &sysapi.RegisterManagerRequest{Name: "control-plane", ContractPermits: permits})

	if _, ok := w.answer(t).(*apphost.AccessToken); !ok {
		t.Fatal("answer is not an access token")
	}
	got := make([]string, len(apps.permits))
	for i, p := range apps.permits {
		got[i] = fmt.Sprintf("%v/%v", p.Action, p.Delegation)
	}
	if want := []string{"mod.auth.admin_network_action/1", "mod.auth.sudo_action/0"}; !slices.Equal(got, want) || !apps.allowSudo {
		t.Fatalf("ProvisionApp got permits %v, allowSudo %v; want %v, true", got, apps.allowSudo, want)
	}
}

// TestRegisterManagerRefusesANodeThatIsNotFresh: an appointed, a claimed and
// a formerly owned node answer ErrNotFresh and issue no token.
func TestRegisterManagerRefusesANodeThatIsNotFresh(t *testing.T) {
	ctx := astral.NewContext(nil)

	appointed, appointedApps, _ := freshModule()
	first := astral.GenerateIdentity()
	appointed.appointment.Manager.Set(ctx, first)

	claimed, claimedApps, _ := freshModule()
	claimed.User = &stubUser{id: astral.GenerateIdentity(), ready: closedChan()}

	owned, ownedApps, _ := freshModule()
	owned.User = &stubUser{ready: closedChan(), owned: true}

	for name, c := range map[string]struct {
		mod  *Module
		apps *fakeApphost
	}{"appointed": {appointed, appointedApps}, "claimed": {claimed, claimedApps}, "owned before": {owned, ownedApps}} {
		w := registerManager(t, c.mod, &sysapi.RegisterManagerRequest{})
		if got := w.refusal(t); got != sysapi.ErrNotFresh.Error() {
			t.Fatalf("%v: refusal %q; want %q", name, got, sysapi.ErrNotFresh)
		}
		if n := c.apps.issued(); n != 0 {
			t.Fatalf("%v: issued %d tokens; want none", name, n)
		}
	}
	if !appointed.Manager().IsEqual(first) {
		t.Fatal("a refused appointment replaced the manager")
	}
}

// TestRegisterManagerAppointsOnce: of concurrent appointments exactly one
// commits.
func TestRegisterManagerAppointsOnce(t *testing.T) {
	mod, apps, _ := freshModule()

	const n = 8
	var wg sync.WaitGroup
	answers := make(chan astral.Object, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers <- registerManager(t, mod, &sysapi.RegisterManagerRequest{}).answer(t)
		}()
	}
	wg.Wait()
	close(answers)

	var tokens []*apphost.AccessToken
	for a := range answers {
		if token, ok := a.(*apphost.AccessToken); ok {
			tokens = append(tokens, token)
		}
	}
	if len(tokens) != 1 {
		t.Fatalf("%d appointments answered a token; want one", len(tokens))
	}
	if !mod.Manager().IsEqual(tokens[0].Identity) {
		t.Fatal("the manager is not the identity of the one token")
	}
	if got := apps.issued(); got != 1 {
		t.Fatalf("issued %d tokens; want one", got)
	}
}

// TestRegisterManagerRefusesPolicies: a request that names any policy binding
// answers sys.ErrPoliciesRemoved and writes nothing, with or without the user
// module.
func TestRegisterManagerRefusesPolicies(t *testing.T) {
	for name, c := range map[string]struct {
		bindings []*sysapi.PolicyBinding
		noUser   bool
	}{
		"app_register": {bindings: []*sysapi.PolicyBinding{{Policy: sysapi.PolicyAppRegister, Operation: "cp.approve_app"}}},
		"swarm_join":   {bindings: []*sysapi.PolicyBinding{{Policy: sysapi.PolicySwarmJoin, Operation: "cp.approve_join"}}},
		"unknown":      {bindings: []*sysapi.PolicyBinding{{Policy: "approve_everything", Operation: "x.y"}}},
		"no operation": {bindings: []*sysapi.PolicyBinding{{Policy: sysapi.PolicyAppRegister}}},
		"without the user module": {
			bindings: []*sysapi.PolicyBinding{{Policy: sysapi.PolicySwarmJoin, Operation: "x.y"}},
			noUser:   true,
		},
	} {
		mod, apps, _ := freshModule()
		if c.noUser {
			mod.User = nil
		}
		w := registerManager(t, mod, &sysapi.RegisterManagerRequest{Policies: c.bindings})
		if got := w.refusal(t); got != sys.ErrPoliciesRemoved.Error() {
			t.Fatalf("%v: refusal %q; want %q", name, got, sys.ErrPoliciesRemoved)
		}
		if !mod.Manager().IsZero() || apps.issued() != 0 {
			t.Fatalf("%v: a refused request appointed or issued a token", name)
		}
	}
}

// TestRegisterManagerLeavesTheNodeFreshOnFailure: a failure before the record
// leaves the node fresh, and a retry appoints.
func TestRegisterManagerLeavesTheNodeFreshOnFailure(t *testing.T) {
	mod, apps, _ := freshModule()

	apps.err = errProvisionRefused
	w := registerManager(t, mod, &sysapi.RegisterManagerRequest{})
	if got := w.refusal(t); !strings.Contains(got, errProvisionRefused.Error()) {
		t.Fatalf("refusal %q; want %q", got, errProvisionRefused)
	}
	if got := mod.NodeState(astral.NewContext(nil)); got != user.StateFresh {
		t.Fatalf("state after failure = %v; want fresh", got)
	}

	apps.err = nil
	if _, ok := registerManager(t, mod, &sysapi.RegisterManagerRequest{}).answer(t).(*apphost.AccessToken); !ok {
		t.Fatal("the retry answered no token")
	}
	if mod.Manager().IsZero() {
		t.Fatal("the retry appointed no manager")
	}
}

// TestRegisterManagerRefusesTheNetworkOrigin: an identity minted over a link
// cannot become the manager.
func TestRegisterManagerRefusesTheNetworkOrigin(t *testing.T) {
	mod, apps, _ := freshModule()
	q := localQuery(sysapi.MethodRegisterManager)
	q.Extra.Set("origin", astral.OriginNetwork)

	w := routeSending(t, mod.OpRegisterManager, q, &sysapi.RegisterManagerRequest{})
	if got := w.refusal(t); got == "" || !mod.Manager().IsZero() || apps.issued() != 0 {
		t.Fatalf("refusal %q, manager %v; want a refusal and no manager", got, mod.Manager())
	}
}
