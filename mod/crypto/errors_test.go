package crypto

import (
	"errors"
	"strings"
	"testing"

	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
)

func TestErrKeyNotHeldErrorWithoutKey(t *testing.T) {
	const want = "no signing scheme available for an absent key"

	if got := (&ErrKeyNotHeld{}).Error(); got != want {
		t.Fatalf("Error() = %q; want %q", got, want)
	}
}

func TestErrKeyNotHeldErrorNamesTheKey(t *testing.T) {
	key := secp256k1api.PublicKey(secp256k1api.New())
	text, err := key.MarshalText()
	if err != nil {
		t.Fatalf("MarshalText err = %v; want nil", err)
	}

	got := (&ErrKeyNotHeld{Key: key}).Error()

	for _, want := range []string{string(text), "crypto.register_signer"} {
		if !strings.Contains(got, want) {
			t.Errorf("Error() = %q; want it to contain %q", got, want)
		}
	}
}

func TestErrKeyNotHeldUnwrapMatchesErrUnsupported(t *testing.T) {
	err := &ErrKeyNotHeld{Key: secp256k1api.PublicKey(secp256k1api.New())}

	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("errors.Is(%v, ErrUnsupported) = false; want true", err)
	}
}

func TestErrKeyNotHeldIs(t *testing.T) {
	held := &ErrKeyNotHeld{Key: secp256k1api.PublicKey(secp256k1api.New())}

	tests := []struct {
		name   string
		err    error
		target error
		want   bool
	}{
		{"any key matches the zero value", held, &ErrKeyNotHeld{}, true},
		{"zero value matches a keyed value", &ErrKeyNotHeld{}, held, true},
		{"foreign sentinel", &ErrKeyNotHeld{}, ErrForeignKey, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := errors.Is(tt.err, tt.target); got != tt.want {
				t.Fatalf("errors.Is(%v, %v) = %v; want %v", tt.err, tt.target, got, tt.want)
			}
		})
	}
}
