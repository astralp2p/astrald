package nodes

import (
	"testing"

	"github.com/astralp2p/astrald/mod/nodes/frames"
)

func TestErrPeerClosedError(t *testing.T) {
	cases := []struct {
		reason frames.CloseReason
		want   string
	}{
		{frames.CloseExcess, "peer closed the link (excess)"},
		{frames.CloseReason(9), "peer closed the link (reason 9)"},
	}

	for _, tc := range cases {
		if got := (&ErrPeerClosed{Reason: tc.reason}).Error(); got != tc.want {
			t.Errorf("(&ErrPeerClosed{Reason: %d}).Error() = %q; want %q", uint8(tc.reason), got, tc.want)
		}
	}
}
