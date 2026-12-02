package nat

import (
	"testing"

	natapi "github.com/astralp2p/astral-go/api/nat"
)

func TestOpNodePunch_ReadyBeforeOfferAnswersAnError(t *testing.T) {
	mod := listHolesModule(t, nil)
	mod.IP = &fixedIPs{ips: parseIPs("8.8.8.8")}
	mod.enabled.Store(true)
	w := newRecordingWriter()

	in := consumeResponderRoute(t, mod.OpNodePunch, "nat.node_punch", w)
	consumeResponderSend(t, in, &natapi.PunchSignal{Signal: natapi.PunchSignalTypeReady})
	answers := listHolesAnswers(t, w)

	if len(answers) != 1 {
		t.Fatalf("the op answered %v; want one error_message", answers)
	}
	consumeResponderCheckError(t, answers[0], "expected offer, got ready")
	if holes := mod.pool.GetAll(); len(holes) != 0 {
		t.Fatalf("the pool holds %d holes; want none", len(holes))
	}
}
