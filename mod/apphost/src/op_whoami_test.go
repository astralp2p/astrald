package apphost

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

// note: apphost.whoami answers the caller's own identity, and the bare module
// shows it reads no module state on the way.
func TestOpWhoamiAnswersTheCaller(t *testing.T) {
	mod := &Module{}
	caller := astral.GenerateIdentity()
	w := newRecordingWriter()

	if err := route(t, mod.OpWhoami, caller, "apphost.whoami", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	id, ok := opTokensAnswer(t, w).(*astral.Identity)
	if !ok {
		t.Fatal("apphost.whoami answered no identity")
	}
	if !id.IsEqual(caller) {
		t.Fatalf("apphost.whoami answered %v; want the caller %v", id, caller)
	}
}
