package nat

import (
	"errors"
	"testing"
	"time"

	natapi "github.com/astralp2p/astral-go/api/nat"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/mod/dir"
)

// note: listHolesErrDir fails every identity resolution with err.
type listHolesErrDir struct {
	dir.Module
	err error
}

func (d *listHolesErrDir) ResolveIdentity(string) (*astral.Identity, error) { return nil, d.err }

// note: listHolesModule is an admitting module whose pool holds holes.
func listHolesModule(t *testing.T, d dir.Module, holes ...*Hole) *Module {
	t.Helper()
	mod := &Module{
		Deps: Deps{Auth: &recordingAuth{verdict: true}, Dir: d},
		log:  log.New(nil),
	}
	mod.pool = NewHolePool(mod)
	for _, h := range holes {
		if err := mod.pool.Add(h); err != nil {
			t.Fatalf("add hole %v: %v", h.Nonce, err)
		}
	}
	return mod
}

// note: listHolesAnswers waits for the op to close the connection and decodes its answers.
func listHolesAnswers(t *testing.T, w *recordingWriter) []astral.Object {
	t.Helper()
	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the connection")
	}
	return w.objects(t)
}

// note: listHoles routes nat.list_holes with queryString and returns the answers.
func listHoles(t *testing.T, mod *Module, queryString string) []astral.Object {
	t.Helper()
	w := newRecordingWriter()
	if err := route(t, mod.OpListHoles, astral.GenerateIdentity(), queryString, w); err != nil {
		t.Fatalf("route: %v", err)
	}
	return listHolesAnswers(t, w)
}

// note: listHolesNonces returns the hole nonces in answer order and requires a final EOS.
func listHolesNonces(t *testing.T, answers []astral.Object) []astral.Nonce {
	t.Helper()
	if len(answers) == 0 || answers[len(answers)-1].ObjectType() != (&astral.EOS{}).ObjectType() {
		t.Fatalf("the op answered %v; want answers ending in EOS", answers)
	}
	var nonces []astral.Nonce
	for _, obj := range answers[:len(answers)-1] {
		h, ok := obj.(*natapi.Hole)
		if !ok {
			t.Fatalf("the op answered %v; want only holes before EOS", obj)
		}
		nonces = append(nonces, h.Nonce)
	}
	return nonces
}

func TestOpListHoles_EmptyPoolAnswersOnlyEOS(t *testing.T) {
	mod := listHolesModule(t, nil)

	nonces := listHolesNonces(t, listHoles(t, mod, "nat.list_holes"))

	if len(nonces) != 0 {
		t.Fatalf("the op listed holes %v; want none", nonces)
	}
}

func TestOpListHoles_IdentityFiltersByPeer(t *testing.T) {
	self, p, q := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := listHolesModule(t, &oneIdentityDir{id: p}, poolHole(1, self, p), poolHole(2, q, self))

	nonces := listHolesNonces(t, listHoles(t, mod, "nat.list_holes?identity=p"))

	if len(nonces) != 1 || nonces[0] != 1 {
		t.Fatalf("the op listed holes %v; want only nonce 1", nonces)
	}
}

func TestOpListHoles_NoIdentityListsEveryHole(t *testing.T) {
	self := astral.GenerateIdentity()
	mod := listHolesModule(t, nil,
		poolHole(1, self, astral.GenerateIdentity()),
		poolHole(2, astral.GenerateIdentity(), self),
	)

	nonces := listHolesNonces(t, listHoles(t, mod, "nat.list_holes"))

	// note: the pool is a map, so the listing order is unspecified.
	seen := map[astral.Nonce]bool{}
	for _, n := range nonces {
		seen[n] = true
	}
	if len(nonces) != 2 || !seen[1] || !seen[2] {
		t.Fatalf("the op listed holes %v; want nonces 1 and 2", nonces)
	}
}

func TestOpListHoles_ResolveErrorAnswersTheError(t *testing.T) {
	errResolve := errors.New("resolve failed")
	self := astral.GenerateIdentity()
	mod := listHolesModule(t, &listHolesErrDir{err: errResolve}, poolHole(1, self, astral.GenerateIdentity()))

	answers := listHoles(t, mod, "nat.list_holes?identity=p")

	if len(answers) != 1 {
		t.Fatalf("the op answered %v; want one error_message", answers)
	}
	msg, ok := answers[0].(*astral.ErrorMessage)
	if !ok || msg.Error() != errResolve.Error() {
		t.Fatalf("the op answered %v; want error_message %q", answers[0], errResolve)
	}
}
