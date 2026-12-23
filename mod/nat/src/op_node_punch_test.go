package nat

import (
	"testing"

	natapi "github.com/astralp2p/astral-go/api/nat"
	"github.com/astralp2p/astral-go/astral"
)

func TestOpNodePunch_ReadyBeforeOfferAnswersAnError(t *testing.T) {
	// note: the pool holds one unrelated hole, so a hole the op adds or removes changes the pool.
	held := poolHole(1, astral.GenerateIdentity(), astral.GenerateIdentity())
	mod := newAdmittingModule(t, nil, held)
	mod.IP = &fixedIPs{ips: parseIPs("8.8.8.8")}
	mod.enabled.Store(true)
	w := newRecordingWriter()

	in := consumeResponderRoute(t, mod.OpNodePunch, astral.GenerateIdentity(), "nat.node_punch", w)
	consumeResponderSend(t, in, &natapi.PunchSignal{Signal: natapi.PunchSignalTypeReady})
	answers := awaitAnswers(t, w)

	if len(answers) != 1 {
		t.Fatalf("the op answered %v; want one error_message", answers)
	}
	checkErrorMessage(t, answers[0], "expected offer, got ready")
	if holes := mod.pool.GetAll(); len(holes) != 1 || holes[0] != held {
		t.Fatalf("the pool holds %v; want only the nonce 1 hole", holes)
	}
}
