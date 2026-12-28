package apphost

import (
	"testing"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// vfsOps are the ops of the vfs module that the gate must refuse without a token.
var vfsOps = []string{
	"vfs.ls", "vfs.stat", "vfs.statfs", "vfs.read", "vfs.write", "vfs.mkdir",
	"vfs.move", "vfs.remove", "vfs.touch", "vfs.volumes", "vfs.create", "vfs.set_quota",
	"vfs.set_evaluator", "vfs.chtimes", "vfs.watch",
}

// TestGateRefusesEveryVFSOpWithoutAToken: a local session without a token reaches no vfs op, in
// any node state, with the default gate.
func TestGateRefusesEveryVFSOpWithoutAToken(t *testing.T) {
	cfg := defaultConfig()

	for _, op := range vfsOps {
		if gateLists(cfg.Gate.Tokenless, op) {
			t.Errorf("the token-less list names %v", op)
		}
		if gateLists(cfg.Gate.States.Unclaimed, op) || gateLists(cfg.Gate.States.Fresh, op) {
			t.Errorf("an unclaimed or fresh list names %v", op)
		}
	}

	ctx := astral.NewContext(nil)
	for _, state := range []string{user.StateFresh, user.StateUnclaimed, user.StateClaimed} {
		mod := stateModule(t, state)
		for _, op := range vfsOps {
			q := &astral.Query{QueryString: astral.String32(op)}
			if mod.gateAdmits(ctx, q, true) {
				t.Errorf("the gate admitted %v to a token-less session in state %v", op, state)
			}
		}
	}
}
