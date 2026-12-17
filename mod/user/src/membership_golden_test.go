package user

import (
	"bytes"
	"encoding/hex"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// goldenMemberships are the Membership by which the secp256k1 generator G
// admits 2G with the member role, expiring 2027-12-08 00:00:00 UTC, without
// and with a RequestID: the contract vectors of astral-go
// api/user/testdata/swarmstate_vectors.json with the clause type
// mod.user.swarm_member_role in place of mod.user.member_action. encoded is astral.EncodeBytes, id is
// astral.ResolveObjectID.
var goldenMemberships = []struct {
	name      string
	requestID *astral.ObjectID
	encoded   string
	id        string
}{
	{
		name:    "nil request id",
		encoded: "116d6f642e617574682e636f6e7472616374010279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f817980102c6047f9441ed7d6d3045406e95c07cd85c778e4b8cef3ca7abac09b95c709ee500000001011a6d6f642e757365722e737761726d5f6d656d6265725f726f6c650000195f280aa9d8000000",
		id:      "data1em7kp1b8nniocf9gfgii9c3hm5xhmcjofugwj7mixfyb6ou131wti",
	},
	{
		name:      "set request id",
		requestID: goldenRequestID(),
		encoded:   "116d6f642e617574682e636f6e7472616374010279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f817980102c6047f9441ed7d6d3045406e95c07cd85c778e4b8cef3ca7abac09b95c709ee500000001011a6d6f642e757365722e737761726d5f6d656d6265725f726f6c650000195f280aa9d800000100000000000004d2abababababababababababababababababababababababababababababababab",
		id:        "data1k5ui5kjzdhfbbf8pbezhywc8p9ck9qiypmkh8h3mxeeqfauy68jsf",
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
			c, err := user.NewMembership(issuer, subject, g.requestID, astral.Time(time.Date(2027, 12, 8, 0, 0, 0, 0, time.UTC)))
			if err != nil {
				t.Fatalf("new membership: %v", err)
			}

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
