package tor

import (
	"errors"
	"strings"
	"testing"

	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/resources"
)

// failingYAMLAssets answers every LoadYAML with err.
//
// why: the embedded nil interface satisfies assets.Assets without implementing it, so any other
// method panics, which asserts that a failed config read ends Load before it touches anything else.
type failingYAMLAssets struct {
	assets.Assets
	err error
}

func (a failingYAMLAssets) LoadYAML(string, any) error { return a.err }

// TestLoadReturnsConfigReadError: an error from reading tor.yaml other than not-found fails Load.
func TestLoadReturnsConfigReadError(t *testing.T) {
	errBoom := errors.New("boom")

	mod, err := Loader{}.Load(nil, failingYAMLAssets{err: errBoom}, nil)
	if !errors.Is(err, errBoom) {
		t.Fatalf("Load error = %v, want %v", err, errBoom)
	}
	if mod != nil {
		t.Errorf("Load returned module %v with the error", mod)
	}
}

// TestLoadWithoutConfigFileUsesDefaults: a missing tor.yaml is not an error, and the module keeps
// the default config.
func TestLoadWithoutConfigFileUsesDefaults(t *testing.T) {
	loaded, err := Loader{}.Load(nil, failingYAMLAssets{err: resources.ErrNotFound}, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	mod := loaded.(*Module)
	if want := defaultConfig().ControlAddr; mod.config.ControlAddr != want {
		t.Errorf("control_addr = %q, want the default %q", mod.config.ControlAddr, want)
	}
	if mod.torServer == nil || mod.proxy == nil {
		t.Errorf("Load left torServer = %v, proxy = %v, want both set", mod.torServer, mod.proxy)
	}
}

// TestLoadRejectsInvalidAddresses: an address tor.yaml gets wrong fails Load with a message
// that names the key.
func TestLoadRejectsInvalidAddresses(t *testing.T) {
	var tests = []struct {
		name   string
		config string
		want   string
	}{
		{"relative control socket", "control_addr: unix:relative/ctl\n", "tor.yaml control_addr"},
		{"onion target path with a space", "onion_target: unix:/tmp/a b\n", "cannot take a unix path with a space"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mod, err := Loader{}.Load(nil, yamlAssets{yaml: test.config}, nil)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Load error = %v, want one containing %q", err, test.want)
			}
			if mod != nil {
				t.Errorf("Load returned module %v with the error", mod)
			}
		})
	}
}
