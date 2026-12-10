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

// TestLoadRefusesRemovedKeys: the strict decode refuses a user.yaml that
// still sets a removed key, and the refusal names the key. A user.yaml that
// sets none loads, and so does a node without a user.yaml.
func TestLoadRefusesRemovedKeys(t *testing.T) {
	for name, config := range map[string]string{"no file": "", "empty": "{}\n"} {
		if err := loadUserConfig(t, config); err != nil {
			t.Fatalf("%v: a user.yaml without a removed key was refused: %v", name, err)
		}
	}

	for key, config := range map[string]string{
		"policies":              "policies: {}\n",
		"reconcile_interval":    "reconcile_interval: 1m\n",
		"sibling_sync_interval": "sibling_sync_interval: 6h\n",
		"sibling_sync_disabled": "sibling_sync_disabled: true\n",
	} {
		err := loadUserConfig(t, config)
		if err == nil {
			t.Errorf("a user.yaml with %v loaded", key)
		} else if !strings.Contains(err.Error(), key) {
			t.Errorf("the refusal %q does not name %v", err, key)
		}
	}
}
