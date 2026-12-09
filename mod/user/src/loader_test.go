package user

import (
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/resources"
)

// loadUserConfig loads the module over an in-memory resource set holding
// config as user.yaml, or no file when config is empty.
func loadUserConfig(t *testing.T, config string) error {
	t.Helper()

	res := resources.NewMemResources()
	if config != "" {
		if err := res.Write("user.yaml", []byte(config)); err != nil {
			t.Fatalf("write user.yaml: %v", err)
		}
	}
	a, err := assets.NewCoreAssets(res)
	if err != nil {
		t.Fatalf("assets: %v", err)
	}

	_, err = Loader{}.Load(&identityNode{id: astral.GenerateIdentity()}, a, log.New(nil))
	return err
}

// TestNodeStartsWithoutContractAcceptKey: the contract_accept policy is gone,
// so a user.yaml that still sets it is refused by the strict decode and names
// the key, while one without it starts.
func TestNodeStartsWithoutContractAcceptKey(t *testing.T) {
	if err := loadUserConfig(t, "policies:\n  swarm_join: accept_all\n"); err != nil {
		t.Fatalf("a user.yaml without policies.contract_accept was refused: %v", err)
	}

	err := loadUserConfig(t, "policies:\n  contract_accept: accept_all\n")
	if err == nil {
		t.Fatal("a user.yaml with policies.contract_accept loaded")
	}
	if !strings.Contains(err.Error(), "contract_accept") {
		t.Fatalf("the refusal %q does not name contract_accept", err)
	}
}
