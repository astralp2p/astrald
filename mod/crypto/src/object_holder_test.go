package crypto

import (
	"testing"

	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
)

// TestHoldObjectFailsSafeWhenTheIndexIsUnreadable: a lookup error holds the
// object, so a broken index never lets a key be dropped.
func TestHoldObjectFailsSafeWhenTheIndexIsUnreadable(t *testing.T) {
	mod := newKeyIndexModule(t)
	unrelatedID := mustObjectID(t, astral.NewString8("unrelated"))

	if mod.HoldObject(unrelatedID) {
		t.Fatal("HoldObject(unrelated id) = true on a healthy index; want false")
	}

	sqlDB, err := mod.db.DB.DB()
	if err != nil {
		t.Fatalf("db handle: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	if !mod.HoldObject(unrelatedID) {
		t.Error("HoldObject(unrelated id) = false on a closed index; want true")
	}
	if !mod.HoldObject(mustObjectID(t, secp256k1.New())) {
		t.Error("HoldObject(key id) = false on a closed index; want true")
	}
}
