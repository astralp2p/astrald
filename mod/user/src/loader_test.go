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

// TestNodeStartsWithoutUserPoliciesKey: the user module has no admission
// policy left, so a user.yaml that still sets any of the policies is refused
// by the strict decode and names the key, while one without it starts.
func TestNodeStartsWithoutUserPoliciesKey(t *testing.T) {
	for name, config := range map[string]string{
		"no file":  "",
		"settings": "reconcile_interval: 1h\n",
	} {
		if err := loadUserConfig(t, config); err != nil {
			t.Fatalf("%v: a user.yaml without policies was refused: %v", name, err)
		}
	}

	for _, key := range []string{"swarm_join", "swarm_invite", "contract_accept"} {
		err := loadUserConfig(t, "policies:\n  "+key+": accept_all\n")
		if err == nil {
			t.Fatalf("a user.yaml with policies.%v loaded", key)
		}
		if !strings.Contains(err.Error(), "policies") {
			t.Fatalf("the refusal %q does not name policies", err)
		}
	}
}
