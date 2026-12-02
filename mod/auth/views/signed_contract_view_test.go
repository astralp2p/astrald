package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

func TestSignedContractViewRender(t *testing.T) {
	issuer := astral.GenerateIdentity()
	subject := astral.GenerateIdentity()
	contract := &auth.SignedContract{Contract: &auth.Contract{
		Issuer:    issuer,
		Subject:   subject,
		ExpiresAt: astral.Time(time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)),
	}}

	got := SignedContractView{SignedContract: contract}.Render()

	// note: the milliseconds render in a separate style, so only the seconds-precision prefix is contiguous.
	// why: the issuer-to-subject order is the direction of the grant, so a swap must fail.
	for _, want := range []string{"Signed contract", issuer.String() + " -> " + subject.String(), "until", "2030-01-02 03:04:05"} {
		if !strings.Contains(got, want) {
			t.Errorf("Render() = %q; want it to contain %q", got, want)
		}
	}
}
