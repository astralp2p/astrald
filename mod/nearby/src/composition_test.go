package nearby

import (
	"errors"
	"testing"

	nearbyapi "github.com/astralp2p/astral-go/api/nearby"
	"github.com/astralp2p/astral-go/astral"
	nearbymod "github.com/astralp2p/astrald/mod/nearby"
)

func newTestComposition(receiver *astral.Identity) *Composition {
	return &Composition{
		receiver: receiver,
		s:        &nearbyapi.StatusMessage{Attachments: astral.NewBundle()},
	}
}

// Receiver returns the identity the composition is scoped to.
func TestCompositionReceiverIsTheScopedIdentity(t *testing.T) {
	receiver := astral.GenerateIdentity()
	if got := newTestComposition(receiver).Receiver(); !got.IsEqual(receiver) {
		t.Fatalf("Receiver() = %v; want %v", got, receiver)
	}
}

// Attach appends an object of exactly MaxAttachmentSize bytes and refuses one byte more,
// leaving the bundle as it was.
func TestCompositionAttachEnforcesTheSizeLimit(t *testing.T) {
	// note: an untyped Blob serializes to its bytes alone, so its ObjectID.Size is its length.
	cases := []struct {
		name string
		size int
		want error
	}{
		{"at the limit", MaxAttachmentSize, nil},
		{"above the limit", MaxAttachmentSize + 1, nearbymod.ErrObjectTooLarge},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			comp := newTestComposition(astral.Anyone)
			blob := astral.Blob(make([]byte, tc.size))

			if err := comp.Attach(&blob); !errors.Is(err, tc.want) {
				t.Fatalf("Attach(%d bytes) = %v; want %v", tc.size, err, tc.want)
			}

			wantAttached := 0
			if tc.want == nil {
				wantAttached = 1
			}
			if n := len(comp.s.Attachments.Objects()); n != wantAttached {
				t.Fatalf("the bundle holds %d objects; want %d", n, wantAttached)
			}
		})
	}
}
