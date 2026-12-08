package user

import (
	"bytes"
	"encoding/hex"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// goldenMemberships are the vectors astral-go main cff1c5d1 wrote for the
// claim membership by which the secp256k1 generator G admits 2G, expiring
// 2027-12-08 00:00:00 UTC, without and with a RequestID (astral-go
// api/auth/contract_test.go). encoded is astral.EncodeBytes, id is
// astral.ResolveObjectID.
var goldenMemberships = []struct {
	name      string
	requestID *astral.ObjectID
	encoded   string
	id        string
}{
	{
		name:    "nil request id",
		encoded: "116d6f642e617574682e636f6e7472616374010279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f817980102c6047f9441ed7d6d3045406e95c07cd85c778e4b8cef3ca7abac09b95c709ee50000000101216d6f642e757365722e70726976696c656765645f6d656d6265725f616374696f6e0000195f280aa9d8000000",
		id:      "data1ear73ftzzqitgrsneg4osijwkup9g6uiffotic6q64uw91xqhfu3g",
	},
	{
		name:      "set request id",
		requestID: goldenRequestID(),
		encoded:   "116d6f642e617574682e636f6e7472616374010279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f817980102c6047f9441ed7d6d3045406e95c07cd85c778e4b8cef3ca7abac09b95c709ee50000000101216d6f642e757365722e70726976696c656765645f6d656d6265725f616374696f6e0000195f280aa9d800000100000000000004d2abababababababababababababababababababababababababababababababab",
		id:        "data1mjttfaf9gwswock4i7zhgheosfx3fuegqpfx4c9k8papd8azw1igi",
	},
}

func goldenRequestID() *astral.ObjectID {
	id := &astral.ObjectID{Size: 1234}
	copy(id.Hash[:], bytes.Repeat([]byte{0xab}, 32))
	return id
}

// TestMembershipGoldenBytes pins the astral-go line this module builds
// against: a membership from user.NewMembership encodes, byte for byte, as
// astral-go main encodes it, so the object ID and the signed hash agree.
func TestMembershipGoldenBytes(t *testing.T) {
	issuer, err := astral.ParseIdentity("0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798")
	if err != nil {
		t.Fatalf("issuer: %v", err)
	}
	subject, err := astral.ParseIdentity("02c6047f9441ed7d6d3045406e95c07cd85c778e4b8cef3ca7abac09b95c709ee5")
	if err != nil {
		t.Fatalf("subject: %v", err)
	}

	for _, g := range goldenMemberships {
		t.Run(g.name, func(t *testing.T) {
			c, err := user.NewMembership(issuer, subject, user.TierPrivilegedMember, g.requestID, time.Hour)
			if err != nil {
				t.Fatalf("new membership: %v", err)
			}
			c.ExpiresAt = astral.Time(time.Date(2027, 12, 8, 0, 0, 0, 0, time.UTC))

			b, err := astral.EncodeBytes(c)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			if got := hex.EncodeToString(b); got != g.encoded {
				t.Fatalf("encoding:\n got %v\nwant %v", got, g.encoded)
			}
			id, err := astral.ResolveObjectID(c)
			if err != nil {
				t.Fatalf("object id: %v", err)
			}
			if id.String() != g.id {
				t.Fatalf("object id: got %v, want %v", id, g.id)
			}
		})
	}
}
