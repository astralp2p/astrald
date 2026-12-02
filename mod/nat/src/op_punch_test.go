package nat

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	natmod "github.com/astralp2p/astrald/mod/nat"
)

// note: opPunchAnswer routes nat.punch on mod and returns its single answer.
func opPunchAnswer(t *testing.T, mod *Module) astral.Object {
	t.Helper()
	w := newRecordingWriter()
	if err := route(t, mod.OpPunch, astral.GenerateIdentity(), "nat.punch?identity=peer", w); err != nil {
		t.Fatalf("route: %v", err)
	}
	answers := awaitAnswers(t, w)
	if len(answers) != 1 {
		t.Fatalf("the op answered %v; want one object", answers)
	}
	return answers[0]
}

func TestOpPunch_IPv6OnlyAnswersNoSuitableIP(t *testing.T) {
	// note: a resolution answers errResolve, so the ErrNoSuitableIP answer shows the IP check runs first.
	errResolve := errors.New("resolve ran before the IP check")
	mod := newAdmittingModule(t, &resolveErrDir{err: errResolve})
	mod.IP = &fixedIPs{ips: parseIPs("2001:4860:4860::8888")}

	answer := opPunchAnswer(t, mod)

	checkErrorMessage(t, answer, natmod.ErrNoSuitableIP.Error())
}

func TestOpPunch_ResolveErrorAnswersTheError(t *testing.T) {
	errResolve := errors.New("resolve failed")
	mod := newAdmittingModule(t, &resolveErrDir{err: errResolve})
	mod.IP = &fixedIPs{ips: parseIPs("8.8.8.8")}

	answer := opPunchAnswer(t, mod)

	checkErrorMessage(t, answer, errResolve.Error())
}
