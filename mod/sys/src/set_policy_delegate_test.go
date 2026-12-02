package sys

import (
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/policy"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

func TestSetPolicyDelegateSkipsAClearedUserPolicyWithoutTheUserModule(t *testing.T) {
	apps := &fakeApphost{}
	mod := &Module{apphostPolicies: apps}

	if err := mod.setPolicyDelegate(astral.NewContext(nil), sysapi.PolicySwarmJoin, nil); err != nil {
		t.Fatalf("clear swarm_join: %v; want nil", err)
	}
	if len(apps.policies) != 0 {
		t.Fatalf("apphost delegates = %v; want none written", apps.policies)
	}
}

func TestSetPolicyDelegateRefusesAUserPolicyWithoutTheUserModule(t *testing.T) {
	apps := &fakeApphost{}
	mod := &Module{apphostPolicies: apps}

	err := mod.setPolicyDelegate(astral.NewContext(nil), sysapi.PolicySwarmJoin, &policy.Delegate{
		Identity:  astral.GenerateIdentity(),
		Operation: "x.y",
	})
	if err == nil || !strings.Contains(err.Error(), "the user module is not loaded") {
		t.Fatalf("err = %v; want the user module refusal", err)
	}
	if len(apps.policies) != 0 {
		t.Fatalf("apphost delegates = %v; want none written", apps.policies)
	}
}

func TestSetPolicyDelegateAppointsWithoutTheUserModule(t *testing.T) {
	mod, apps, _ := freshModule()
	mod.User = nil

	// note: binding only app_register makes every user policy a cleared delegate, which validateManagerRequest admits.
	w := registerManager(t, mod, &sysapi.RegisterManagerRequest{Policies: []*sysapi.PolicyBinding{
		{Policy: sysapi.PolicyAppRegister, Operation: "x.y"},
	}})

	token, ok := w.answer(t).(*apphost.AccessToken)
	if !ok {
		t.Fatal("answer is not an access token")
	}
	if manager := mod.Manager(); !manager.IsEqual(token.Identity) {
		t.Fatalf("manager = %v; want the token's identity %v", manager, token.Identity)
	}
	if got := mod.NodeState(astral.NewContext(nil)); got != user.StateUnclaimed {
		t.Fatalf("state = %v; want unclaimed", got)
	}

	d := apps.policies[sysapi.PolicyAppRegister]
	if d.IsZero() || !d.Identity.IsEqual(token.Identity) || d.Operation != "x.y" {
		t.Fatalf("app_register delegate = %+v; want the manager's x.y", d)
	}
	if len(apps.policies) != 1 {
		t.Fatalf("apphost delegates = %v; want app_register only", apps.policies)
	}
}
