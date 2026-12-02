package apphost

import (
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
)

func TestNewAppContractGrantsRelayForFromAppToNode(t *testing.T) {
	app := astral.GenerateIdentity()
	node := astral.GenerateIdentity()

	before := time.Now()
	contract, err := NewAppContract(app, node, time.Hour)
	after := time.Now()
	if err != nil {
		t.Fatalf("NewAppContract: %v", err)
	}

	if !contract.Issuer.IsEqual(app) {
		t.Errorf("Issuer = %v, want app %v", contract.Issuer, app)
	}
	if !contract.Subject.IsEqual(node) {
		t.Errorf("Subject = %v, want node %v", contract.Subject, node)
	}
	if len(contract.Permits) != 1 {
		t.Fatalf("len(Permits) = %d, want 1", len(contract.Permits))
	}
	want := nodes.RelayForAction{}.ObjectType()
	if got := string(contract.Permits[0].Action); got != want {
		t.Errorf("Permits[0].Action = %q, want %q", got, want)
	}

	// note: the expiry is bracketed by clock reads taken around the call.
	// why: astral.Time.Time() drops the monotonic reading, so a 1s margin absorbs a wall-clock step.
	lo := before.Add(time.Hour).Add(-time.Second)
	hi := after.Add(time.Hour).Add(time.Second)
	expires := contract.ExpiresAt.Time()
	if expires.Before(lo) || expires.After(hi) {
		t.Errorf("ExpiresAt = %v, want within [%v, %v]", expires, lo, hi)
	}
}

func TestAcceptAllAdmitsWithRequestedPermits(t *testing.T) {
	grant := &auth.Permit{Action: "test.grant_action"}
	contract := &auth.Permit{Action: "test.contract_action"}

	dec, err := AcceptAll(astral.NewContext(nil), &apphostapi.AppRegisterRequest{
		Name:            "app",
		GrantPermits:    []*auth.Permit{grant},
		ContractPermits: []*auth.Permit{contract},
	})
	if err != nil {
		t.Fatalf("AcceptAll: %v", err)
	}

	if !dec.Allow {
		t.Error("Allow = false, want true")
	}
	if len(dec.GrantPermits) != 1 || dec.GrantPermits[0] != grant {
		t.Errorf("GrantPermits = %v, want [%v]", dec.GrantPermits, grant)
	}
	if len(dec.ContractPermits) != 1 || dec.ContractPermits[0] != contract {
		t.Errorf("ContractPermits = %v, want [%v]", dec.ContractPermits, contract)
	}
}

func TestRejectAllRefusesWithNoPermits(t *testing.T) {
	dec, err := RejectAll(astral.NewContext(nil), &apphostapi.AppRegisterRequest{
		Name:            "app",
		GrantPermits:    []*auth.Permit{{Action: "test.grant_action"}},
		ContractPermits: []*auth.Permit{{Action: "test.contract_action"}},
	})
	if err != nil {
		t.Fatalf("RejectAll: %v", err)
	}

	if dec.Allow {
		t.Error("Allow = true, want false")
	}
	if len(dec.GrantPermits) != 0 {
		t.Errorf("GrantPermits = %v, want empty", dec.GrantPermits)
	}
	if len(dec.ContractPermits) != 0 {
		t.Errorf("ContractPermits = %v, want empty", dec.ContractPermits)
	}
}
