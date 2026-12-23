package ether

import (
	"errors"
	"fmt"
	"testing"

	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
)

// failingAssets fails every LoadYAML with err.
//
// why: the embedded nil interface satisfies assets.Assets without implementing it, as in yamlAssets.
type failingAssets struct {
	assets.Assets
	err error
}

func (a failingAssets) LoadYAML(string, any) error { return a.err }

// TestLoadReturnsAConfigLoadError pins that Load fails with the LoadYAML error and no module
// when the config cannot be read.
func TestLoadReturnsAConfigLoadError(t *testing.T) {
	boom := errors.New("boom")

	loaded, err := Loader{}.Load(nil, failingAssets{err: boom}, &log.Logger{})
	if !errors.Is(err, boom) {
		t.Errorf("Load() error = %v; want %v", err, boom)
	}
	if loaded != nil {
		t.Errorf("Load() module = %v; want nil", loaded)
	}
}

// TestLoadDegradesWhenThePortIsBusy pins that a failed UDP bind does not fail Load:
// the module loads with no socket.
func TestLoadDegradesWhenThePortIsBusy(t *testing.T) {
	config := fmt.Sprintf("udp_port: %v\n", holdUDPPort(t))

	loaded, err := Loader{}.Load(nil, yamlAssets{yaml: config}, &log.Logger{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded == nil {
		t.Fatal("Load() module = nil; want the module")
	}

	mod := loaded.(*Module)
	if mod.socket != nil {
		mod.socket.Close()
		t.Error("socket is bound on a busy port")
	}
}
