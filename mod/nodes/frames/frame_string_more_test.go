package frames

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

func TestCloseReasonString(t *testing.T) {
	cases := []struct {
		reason CloseReason
		want   string
	}{
		{CloseClosed, "closed"},
		{CloseExcess, "excess"},
		{CloseShutdown, "shutdown"},
		{CloseReason(3), "reason 3"},
		{CloseReason(255), "reason 255"},
	}

	for _, tc := range cases {
		if got := tc.reason.String(); got != tc.want {
			t.Errorf("CloseReason(%d).String() = %q; want %q", uint8(tc.reason), got, tc.want)
		}
	}
}

func TestCloseString(t *testing.T) {
	cases := []struct {
		reason CloseReason
		want   string
	}{
		{CloseShutdown, "close(shutdown)"},
		{CloseReason(7), "close(reason 7)"},
	}

	for _, tc := range cases {
		if got := (&Close{Reason: tc.reason}).String(); got != tc.want {
			t.Errorf("(&Close{Reason: %d}).String() = %q; want %q", uint8(tc.reason), got, tc.want)
		}
	}
}

func TestMigrateAndResetString(t *testing.T) {
	nonce := astral.NewNonce()

	cases := []struct {
		name  string
		frame Frame
		want  string
	}{
		{"migrate", &Migrate{Nonce: nonce}, "migrate(" + nonce.String() + ")"},
		{"reset", &Reset{Nonce: nonce}, "reset(" + nonce.String() + ")"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.frame.String(); got != tc.want {
				t.Fatalf("String() = %q; want %q", got, tc.want)
			}
		})
	}
}
