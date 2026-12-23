package auth

import (
	"errors"
	"strings"
	"testing"

	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/resources"
	"gorm.io/gorm"
)

// loaderAssets serves the auth config from memory and an in-memory database.
//
// why: the embedded nil interface satisfies assets.Assets without implementing it. Any method other than
// LoadYAML and Database panics, which is the assertion that Load reads its config and opens its database
// and nothing else.
type loaderAssets struct {
	assets.Assets
	config  func(out *Config) error
	opened  *gorm.DB
	dbCalls int
}

func (a *loaderAssets) LoadYAML(_ string, out any) error {
	return a.config(out.(*Config))
}

func (a *loaderAssets) Database() *gorm.DB {
	a.dbCalls++

	return a.opened
}

// loadWithConfig runs Loader.Load over a config that sets the external authorizers.
func loadWithConfig(t *testing.T, configured ...ExternalConfig) (*Module, error) {
	t.Helper()

	a := &loaderAssets{config: func(out *Config) error {
		out.ExternalAuthorizers = configured
		return nil
	}}

	loaded, err := Loader{}.Load(nil, a, nil)
	if err != nil {
		if loaded != nil {
			t.Fatalf("Load failed with %v but returned the module %v", err, loaded)
		}
		return nil, err
	}

	return loaded.(*Module), nil
}

func TestLoadReturnsTheErrorOfAConfigThatCannotBeRead(t *testing.T) {
	bad := errors.New("bad yaml")
	a := &loaderAssets{config: func(*Config) error { return bad }}

	mod, err := Loader{}.Load(nil, a, nil)
	if !errors.Is(err, bad) {
		t.Fatalf("Load error = %v; want %v", err, bad)
	}
	if mod != nil {
		t.Fatalf("Load returned the module %v with the error", mod)
	}
	if a.dbCalls != 0 {
		t.Fatalf("Load opened the database %d times after the config failed", a.dbCalls)
	}
}

func TestLoadRefusesAnAuthorizerWithoutATransport(t *testing.T) {
	mod, err := loadWithConfig(t, ExternalConfig{Endpoint: "grpc://authz.example", Actions: []string{"test.action"}})
	if err == nil {
		t.Fatal("Load accepted an endpoint naming no transport")
	}
	if !strings.HasPrefix(err.Error(), "external authorizer:") || !strings.Contains(err.Error(), "names no transport") {
		t.Fatalf("Load error = %q; want an external authorizer error naming no transport", err)
	}
	if mod != nil {
		t.Fatalf("Load returned the module %v with the error", mod)
	}
}

func TestLoadRefusesARelativeTokenFile(t *testing.T) {
	_, err := loadWithConfig(t, ExternalConfig{Endpoint: "https://authz.example/a", TokenFile: "token"})
	if err == nil {
		t.Fatal("Load accepted a relative token_file")
	}
	if !strings.Contains(err.Error(), "external_authorizers[0].token_file") {
		t.Fatalf("Load error = %q; want it to name external_authorizers[0].token_file", err)
	}
}

func TestLoadRefusesAnAuthorizerNamingNoActions(t *testing.T) {
	_, err := loadWithConfig(t, ExternalConfig{Endpoint: "https://authz.example/a"})
	if err == nil {
		t.Fatal("Load accepted an authorizer naming no actions")
	}
	if !strings.Contains(err.Error(), "no actions named") {
		t.Fatalf("Load error = %q; want it to contain \"no actions named\"", err)
	}
}

// TestLoadWithoutAConfigFileBuildsTheModule: a missing auth.yaml is an empty config, and Load leaves the
// module with its tables migrated.
func TestLoadWithoutAConfigFileBuildsTheModule(t *testing.T) {
	db, err := gorm.Open(assets.SQLiteDialector(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if db.Migrator().HasTable(&dbContract{}) {
		t.Fatal("a fresh database already holds the contract table")
	}
	a := &loaderAssets{
		config: func(*Config) error { return resources.ErrNotFound },
		opened: db,
	}

	loaded, err := Loader{}.Load(nil, a, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	mod, ok := loaded.(*Module)
	if !ok || mod == nil {
		t.Fatalf("Load returned %T; want *Module", loaded)
	}
	if len(mod.config.ExternalAuthorizers) != 0 || len(mod.configured) != 0 {
		t.Fatalf("a missing config left %d external and %d configured authorizers", len(mod.config.ExternalAuthorizers), len(mod.configured))
	}
	if mod.db == nil || mod.db.DB != db {
		t.Fatal("Load did not keep the database of the assets")
	}
	for _, table := range []any{&dbContract{}, &dbContractClause{}} {
		if !db.Migrator().HasTable(table) {
			t.Errorf("Load did not migrate %T", table)
		}
	}
}
