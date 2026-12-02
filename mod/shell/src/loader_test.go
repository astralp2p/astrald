package shell

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/resources"
)

// note: loaderAssets returns in-memory assets holding files, with the shared
// in-memory sqlite database closed when the test ends.
func loaderAssets(t *testing.T, files map[string]string) *assets.CoreAssets {
	t.Helper()

	res := resources.NewMemResources()
	for name, data := range files {
		if err := res.Write(name, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}

	a, err := assets.NewCoreAssets(res)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if db, err := a.Database().DB(); err == nil {
			db.Close()
		}
	})
	return a
}

// note: loaderLoadModule loads the shell module over assets holding files.
func loaderLoadModule(t *testing.T, files map[string]string) *Module {
	t.Helper()

	loaded, err := Loader{}.Load(testNode{id: astral.GenerateIdentity()}, loaderAssets(t, files), log.New(nil))
	if err != nil {
		t.Fatalf("Load() = %v, want nil", err)
	}
	mod, ok := loaded.(*Module)
	if !ok {
		t.Fatalf("Load() returned %T, want *Module", loaded)
	}
	return mod
}

func TestLoaderLoadWithoutConfigListsTheScopedShellOps(t *testing.T) {
	mod := loaderLoadModule(t, nil)

	var names []string
	for _, spec := range mod.scopes.Spec() {
		names = append(names, spec.Name.String())
	}
	slices.Sort(names)

	if want := []string{"shell.shell", "shell.spec"}; !slices.Equal(names, want) {
		t.Fatalf("Spec() names = %q, want %q", names, want)
	}
	if !mod.scopes.HasRoute(".spec") {
		t.Fatal("the root .spec op is not routable")
	}
}

func TestLoaderLoadRejectsAnUnknownConfigKey(t *testing.T) {
	loaded, err := Loader{}.Load(testNode{id: astral.GenerateIdentity()}, loaderAssets(t, map[string]string{"shell.yaml": "x: 1\n"}), log.New(nil))

	if err == nil || !strings.Contains(err.Error(), "shell.yaml") {
		t.Fatalf("Load() = %v, want an error naming shell.yaml", err)
	}
	if loaded != nil {
		t.Fatalf("Load() returned module %v with error %v, want nil", loaded, err)
	}
}

func TestModuleStringNamesTheModule(t *testing.T) {
	if got := (&Module{}).String(); got != "shell" {
		t.Fatalf("String() = %q, want %q", got, "shell")
	}
}

func TestModuleRunReturnsNilWhenTheContextIsCancelled(t *testing.T) {
	ctx, cancel := astral.NewContext(nil).WithCancel()
	cancel()

	done := make(chan error, 1)
	go func() { done <- (&Module{}).Run(ctx) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() = %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run() did not return within 2s of a cancelled context")
	}
}
