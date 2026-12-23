package assets

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/astralp2p/astrald/resources"
)

type yamlConfig struct {
	A int `yaml:"a"`
}

func TestCoreAssetsYAMLRoundTrip(t *testing.T) {
	res := resources.NewMemResources()
	a := &CoreAssets{res: res}

	if err := a.StoreYAML("node", yamlConfig{A: 7}); err != nil {
		t.Fatalf("StoreYAML: %v", err)
	}
	data, err := res.Read("node.yaml")
	if err != nil || string(data) != "a: 7\n" {
		t.Fatalf("resource node.yaml = (%q, %v), want (%q, nil)", data, err, "a: 7\n")
	}

	var out yamlConfig
	if err := a.LoadYAML("node", &out); err != nil {
		t.Fatalf("LoadYAML: %v", err)
	}
	if out.A != 7 {
		t.Fatalf("LoadYAML A = %d, want 7", out.A)
	}
}

func TestCoreAssetsStoreYAMLKeepsSuffix(t *testing.T) {
	res := resources.NewMemResources()
	a := &CoreAssets{res: res}

	if err := a.StoreYAML("x.YAML", yamlConfig{A: 1}); err != nil {
		t.Fatalf("StoreYAML: %v", err)
	}
	if _, err := res.Read("x.YAML"); err != nil {
		t.Fatalf("resource x.YAML: %v, want stored under the given name", err)
	}
	if _, err := res.Read("x.YAML.yaml"); !errors.Is(err, resources.ErrNotFound) {
		t.Fatalf("resource x.YAML.yaml error = %v, want %v", err, resources.ErrNotFound)
	}
}

func TestCoreAssetsLoadYAMLMissing(t *testing.T) {
	a := &CoreAssets{res: resources.NewMemResources()}

	var out yamlConfig
	if err := a.LoadYAML("missing", &out); !errors.Is(err, resources.ErrNotFound) {
		t.Fatalf("LoadYAML(missing) error = %v, want %v", err, resources.ErrNotFound)
	}
}

func TestCoreAssetsLoadYAMLSyntaxError(t *testing.T) {
	res := resources.NewMemResources()
	res.Write("node.yaml", []byte("a: [1\n"))
	a := &CoreAssets{res: res}

	var out yamlConfig
	err := a.LoadYAML("node", &out)
	if err == nil || !strings.HasPrefix(err.Error(), "node.yaml: ") {
		t.Fatalf("LoadYAML(node) error = %v, want an error prefixed %q", err, "node.yaml: ")
	}
}

func TestCoreAssetsLoadYAMLUnknownKey(t *testing.T) {
	res := resources.NewMemResources()
	res.Write("node.yaml", []byte("a: 1\nb: 2\n"))
	a := &CoreAssets{res: res}

	var out yamlConfig
	err := a.LoadYAML("node", &out)
	if err == nil || !strings.HasPrefix(err.Error(), "node.yaml: ") || !strings.Contains(err.Error(), "field b not found") {
		t.Fatalf("LoadYAML(node) error = %v, want an error naming node.yaml and the key b", err)
	}
}

type plainResources struct{}

func (plainResources) Read(string) ([]byte, error)     { return nil, resources.ErrNotFound }
func (plainResources) Write(string, []byte) error      { return nil }
func (plainResources) ReadData(string) ([]byte, error) { return nil, resources.ErrNotFound }
func (plainResources) WriteData(string, []byte) error  { return nil }

func TestCoreAssetsOpenDatabaseErrors(t *testing.T) {
	tests := []struct {
		name   string
		res    resources.Resources
		dbName string
		want   string
	}{
		{name: "empty name", res: resources.NewMemResources(), dbName: "", want: "invalid name"},
		{name: "unsupported backend", res: plainResources{}, dbName: "db", want: "database unavailable"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &CoreAssets{res: tt.res}
			db, err := a.OpenDatabase(tt.dbName)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("OpenDatabase(%q) = (%v, %v), want error %q", tt.dbName, db, err, tt.want)
			}
		})
	}
}

// splitResources keeps config and data names in separate maps, so a passthrough
// that reaches the wrong Resources method misses the value.
type splitResources struct {
	plainResources
	config map[string][]byte
	data   map[string][]byte
}

func newSplitResources() *splitResources {
	return &splitResources{config: map[string][]byte{}, data: map[string][]byte{}}
}

func (r *splitResources) Read(name string) ([]byte, error) {
	if b, ok := r.config[name]; ok {
		return b, nil
	}
	return nil, resources.ErrNotFound
}

func (r *splitResources) Write(name string, b []byte) error {
	r.config[name] = b
	return nil
}

func (r *splitResources) ReadData(name string) ([]byte, error) {
	if b, ok := r.data[name]; ok {
		return b, nil
	}
	return nil, resources.ErrNotFound
}

func (r *splitResources) WriteData(name string, b []byte) error {
	r.data[name] = b
	return nil
}

func TestNewCoreAssetsOpensDefaultDatabase(t *testing.T) {
	res := resources.NewMemResources()

	a, err := NewCoreAssets(res)
	if err != nil {
		t.Fatalf("NewCoreAssets: %v", err)
	}
	if a.Database() == nil {
		t.Fatal("Database() = nil, want the default database")
	}
	if a.Res() != resources.Resources(res) {
		t.Fatal("Res() is not the resources NewCoreAssets was given")
	}
}

func TestNewCoreAssetsFailsWithoutDatabase(t *testing.T) {
	a, err := NewCoreAssets(plainResources{})
	if err == nil || err.Error() != "database unavailable" {
		t.Fatalf("NewCoreAssets(plain) = (%v, %v), want error %q", a, err, "database unavailable")
	}
	if a != nil {
		t.Fatalf("NewCoreAssets(plain) assets = %v, want nil on error", a)
	}
}

func TestCoreAssetsOpenDatabaseFileUnderDataRoot(t *testing.T) {
	root := t.TempDir()
	res, err := resources.NewFileResources(root, false)
	if err != nil {
		t.Fatalf("NewFileResources: %v", err)
	}

	a := &CoreAssets{res: res}
	db, err := a.OpenDatabase("x")
	if err != nil {
		t.Fatalf("OpenDatabase(x): %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.Close()
		}
	})

	if _, err := os.Stat(filepath.Join(res.DataRoot(), "x.db")); err != nil {
		t.Fatalf("database file not under the data root: %v", err)
	}
}

func TestCoreAssetsReadWritePassThroughToConfigNamespace(t *testing.T) {
	res := newSplitResources()
	a := &CoreAssets{res: res}

	if err := a.Write("a", []byte("v")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := a.Read("a")
	if err != nil || !bytes.Equal(got, []byte("v")) {
		t.Fatalf("Read(a) = (%q, %v), want %q", got, err, "v")
	}
	if _, ok := res.data["a"]; ok {
		t.Fatal("Write reached the data namespace")
	}
	if _, err := a.Read("missing"); !errors.Is(err, resources.ErrNotFound) {
		t.Fatalf("Read(missing) error = %v, want resources.ErrNotFound", err)
	}
}

func TestCoreAssetsReadDataWriteDataPassThroughToDataNamespace(t *testing.T) {
	res := newSplitResources()
	a := &CoreAssets{res: res}

	if err := a.WriteData("k", []byte("v")); err != nil {
		t.Fatalf("WriteData: %v", err)
	}
	got, err := a.ReadData("k")
	if err != nil || !bytes.Equal(got, []byte("v")) {
		t.Fatalf("ReadData(k) = (%q, %v), want %q", got, err, "v")
	}
	if _, ok := res.config["k"]; ok {
		t.Fatal("WriteData reached the config namespace")
	}
	if _, err := a.ReadData("missing"); !errors.Is(err, resources.ErrNotFound) {
		t.Fatalf("ReadData(missing) error = %v, want resources.ErrNotFound", err)
	}
}

func TestSQLiteDialectorReturnsDialector(t *testing.T) {
	if SQLiteDialector("file::memory:") == nil {
		t.Fatal("SQLiteDialector(dsn) = nil, want a dialector")
	}
}
