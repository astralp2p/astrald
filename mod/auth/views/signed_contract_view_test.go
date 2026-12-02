package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

func TestSignedContractViewRender(t *testing.T) {
	contract := &auth.SignedContract{Contract: &auth.Contract{
		Issuer:    astral.GenerateIdentity(),
		Subject:   astral.GenerateIdentity(),
		ExpiresAt: astral.Time(time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)),
	}}

	got := SignedContractView{SignedContract: contract}.Render()

	// note: the milliseconds render in a separate style, so only the seconds-precision prefix is contiguous.
	for _, want := range []string{"Signed contract", "->", "until", "2030-01-02 03:04:05"} {
		if !strings.Contains(got, want) {
			t.Errorf("Render() = %q; want it to contain %q", got, want)
		}
	}
}
