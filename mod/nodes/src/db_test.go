package nodes

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

// TestDBRemoveEndpointDeletesOnlyTheKeyedRow: rows (A,tcp,x), (A,tcp,y) and
// (B,tcp,x) are stored. RemoveEndpoint(A,tcp,x) leaves y of A and x of B.
func TestDBRemoveEndpointDeletesOnlyTheKeyedRow(t *testing.T) {
	db := testEndpointDB(t)
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	for _, row := range []struct {
		id   *astral.Identity
		addr string
	}{{a, "192.0.2.1:1"}, {a, "192.0.2.2:2"}, {b, "192.0.2.1:1"}} {
		if err := db.AddEndpoint(row.id, "tcp", row.addr, nil); err != nil {
			t.Fatalf("seed row: %v", err)
		}
	}

	if err := db.RemoveEndpoint(a, "tcp", "192.0.2.1:1"); err != nil {
		t.Fatalf("RemoveEndpoint: %v", err)
	}

	rowsA, err := db.FindEndpoints(a)
	if err != nil || len(rowsA) != 1 || rowsA[0].Address != "192.0.2.2:2" {
		t.Fatalf("rows of A %+v (%v); want only 192.0.2.2:2", rowsA, err)
	}
	rowsB, err := db.FindEndpoints(b)
	if err != nil || len(rowsB) != 1 {
		t.Fatalf("rows of B %+v (%v); want its one row kept", rowsB, err)
	}
}

// TestDBRemoveEndpointOfUnknownRowSucceeds: removing a row never stored
// answers nil and keeps the stored rows.
func TestDBRemoveEndpointOfUnknownRowSucceeds(t *testing.T) {
	db := testEndpointDB(t)
	id := astral.GenerateIdentity()
	if err := db.AddEndpoint(id, "tcp", "192.0.2.1:1", nil); err != nil {
		t.Fatalf("seed row: %v", err)
	}

	if err := db.RemoveEndpoint(id, "tcp", "192.0.2.9:9"); err != nil {
		t.Fatalf("RemoveEndpoint: %v", err)
	}

	rows, err := db.FindEndpoints(id)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows %+v (%v); want the stored row kept", rows, err)
	}
}
