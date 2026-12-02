package core

import (
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/resources"
)

// nodeBareResources is a Resources backend that is neither FileResources nor MemResources.
type nodeBareResources struct{}

func (nodeBareResources) Read(string) ([]byte, error)     { return nil, resources.ErrNotFound }
func (nodeBareResources) Write(string, []byte) error      { return nil }
func (nodeBareResources) ReadData(string) ([]byte, error) { return nil, resources.ErrNotFound }
func (nodeBareResources) WriteData(string, []byte) error  { return nil }

func TestNewNodeRejectsUnknownConfigKey(t *testing.T) {
	res := resources.NewMemResources()
	if err := res.Write("node.yaml", []byte("bogus: 1\n")); err != nil {
		t.Fatal(err)
	}

	node, err := NewNode(astral.GenerateIdentity(), res)
	if err == nil || !strings.HasPrefix(err.Error(), "error loading config: ") {
		t.Fatalf("NewNode = (%v, %v), want an error loading config", node, err)
	}
}

func TestNewNodeRejectsResourcesWithoutDatabase(t *testing.T) {
	node, err := NewNode(astral.GenerateIdentity(), nodeBareResources{})
	if want := "database error: database unavailable"; err == nil || err.Error() != want {
		t.Fatalf("NewNode = (%v, %v), want error %q", node, err, want)
	}
}

func TestNodeIdentityReturnsTheNodeID(t *testing.T) {
	id := astral.GenerateIdentity()
	node, err := NewNode(id, nil)
	if err != nil {
		t.Fatalf("NewNode: %v", err)
	}
	if got := node.Identity(); got != id {
		t.Fatalf("Identity() = %v, want %v", got, id)
	}
}

func TestNodeStartedAtIsZeroBeforeRun(t *testing.T) {
	node, err := NewNode(astral.GenerateIdentity(), nil)
	if err != nil {
		t.Fatalf("NewNode: %v", err)
	}
	if got := node.StartedAt(); !got.IsZero() {
		t.Fatalf("StartedAt() = %v, want the zero time", got)
	}
}
