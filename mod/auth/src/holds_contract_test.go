package auth

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// TestHoldsContractInAnyState: the index holds a contract from issuer to
// subject that carries the action whether the contract is active, expired,
// withdrawn or not yet started, or carries the action among other permits, and
// holds none for another issuer, another subject or another action (D209).
func TestHoldsContractInAnyState(t *testing.T) {
	issuer, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	other := &auth.Permit{Action: "test.other_action"}

	cases := []struct {
		name  string
		store func(t *testing.T, mod *Module)
		want  bool
	}{
		{"active", func(t *testing.T, mod *Module) {
			storeContract(t, mod, signedContract(issuer, subject, time.Hour, hostedAppPermit()))
		}, true},
		{"expired", func(t *testing.T, mod *Module) {
			storeContract(t, mod, signedContract(issuer, subject, -time.Hour, hostedAppPermit()))
		}, true},
		{"withdrawn", func(t *testing.T, mod *Module) {
			storeContract(t, mod, signedContract(issuer, subject, time.Hour, hostedAppPermit()))
			if n, err := mod.WithdrawContractsTo(subject, &apphost.HostedAppAction{}); err != nil || n != 1 {
				t.Fatalf("WithdrawContractsTo = %v, %v; want 1, nil", n, err)
			}
		}, true},
		{"not yet started", func(t *testing.T, mod *Module) {
			id := storeContract(t, mod, signedContract(issuer, subject, time.Hour, hostedAppPermit()))
			err := mod.db.Model(&dbContract{}).Where("object_id = ?", id).Update("starts_at", time.Now().Add(time.Minute).UTC()).Error
			if err != nil {
				t.Fatalf("set starts_at: %v", err)
			}
		}, true},
		{"no contract", func(*testing.T, *Module) {}, false},
		{"from another issuer", func(t *testing.T, mod *Module) {
			storeContract(t, mod, signedContract(astral.GenerateIdentity(), subject, time.Hour, hostedAppPermit()))
		}, false},
		{"to another subject", func(t *testing.T, mod *Module) {
			storeContract(t, mod, signedContract(issuer, astral.GenerateIdentity(), time.Hour, hostedAppPermit()))
		}, false},
		{"for another action", func(t *testing.T, mod *Module) {
			storeContract(t, mod, signedContract(issuer, subject, time.Hour, permit(0)))
		}, false},
		{"among several permits", func(t *testing.T, mod *Module) {
			storeContract(t, mod, signedContract(issuer, subject, time.Hour, permit(0), hostedAppPermit(), other))
		}, true},
		{"several permits for other actions", func(t *testing.T, mod *Module) {
			storeContract(t, mod, signedContract(issuer, subject, time.Hour, permit(0), other))
		}, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mod := testModule(t)
			c.store(t, mod)

			got, err := mod.HoldsContract(issuer, subject, &apphost.HostedAppAction{})
			if err != nil || got != c.want {
				t.Fatalf("HoldsContract = %v, %v; want %v, nil", got, err, c.want)
			}
		})
	}
}
