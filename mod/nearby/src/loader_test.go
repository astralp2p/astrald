package nearby

import (
	"errors"
	"testing"

	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/resources"
)

// failingYAMLAssets answers every LoadYAML with err.
//
// why: the embedded nil interface satisfies assets.Assets without implementing it, so
// any method other than LoadYAML panics.
type failingYAMLAssets struct {
	assets.Assets
	err error
}

func (a failingYAMLAssets) LoadYAML(string, any) error { return a.err }

// Load returns the error of the assets, and no module, when the config file cannot be
// read for a reason other than its absence.
func TestLoadReturnsTheAssetsError(t *testing.T) {
	errRead := errors.New("read nearby.yaml")

	mod, err := Loader{}.Load(nil, failingYAMLAssets{err: errRead}, nil)
	if !errors.Is(err, errRead) {
		t.Fatalf("Load() error = %v; want %v", err, errRead)
	}
	if mod != nil {
		t.Fatalf("Load() = %v; want no module", mod)
	}
}

// Load treats a missing nearby.yaml as an empty config: a module with no mode and no
// silent_listen set.
func TestLoadWithoutAConfigFileLeavesTheSettingsUnset(t *testing.T) {
	loaded, err := Loader{}.Load(nil, failingYAMLAssets{err: resources.ErrNotFound}, nil)
	if err != nil {
		t.Fatalf("Load() = %v; want nil", err)
	}

	mod, ok := loaded.(*Module)
	if !ok {
		t.Fatalf("Load() = %T; want *Module", loaded)
	}
	if mod.config.Mode != nil || mod.config.SilentListen != nil {
		t.Fatalf("config = %+v; want no setting", mod.config)
	}
}
