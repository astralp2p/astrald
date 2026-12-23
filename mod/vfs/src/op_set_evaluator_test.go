package vfs

import (
	"net/url"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

const testEndpoint = "astral://telepathy:vfs.authorize"

// setEvaluator runs vfs.set_evaluator as caller with the origin and returns its caller end.
func (f *manageFixture) setEvaluator(t *testing.T, caller, vfs *astral.Identity, endpoint, origin string) *manageCaller {
	t.Helper()

	qs := "vfs.set_evaluator?vfs=" + vfs.String() + "&endpoint=" + url.QueryEscape(endpoint)

	return manageOpen(t, f.mod.OpSetEvaluator, caller, qs, origin)
}

// TestSetEvaluatorIsAllowedToTheVFSRootCallersAndAdministrators: the VFS identity, the node's user, the node and a
// holder of the manage action set and clear the evaluator.
func TestSetEvaluatorIsAllowedToTheVFSRootCallersAndAdministrators(t *testing.T) {
	f := newManageFixture(t)
	vfs := astral.GenerateIdentity()
	createVFS(t, f.mod, vfs)

	callers := map[string]*astral.Identity{"vfs": vfs, "user": f.user, "node": f.mod.identity, "holder": f.holder}
	for name, caller := range callers {
		manageExpect[*astral.Ack](t, f.setEvaluator(t, caller, vfs, testEndpoint, ""))
		if got := evaluatorOf(t, f.mod, vfs); got != testEndpoint {
			t.Fatalf("%v set the evaluator to %q", name, got)
		}

		manageExpect[*astral.Ack](t, f.setEvaluator(t, caller, vfs, "", ""))
		if got := evaluatorOf(t, f.mod, vfs); got != "" {
			t.Fatalf("%v cleared the evaluator to %q", name, got)
		}
	}
}

// TestSetEvaluatorRefusesEveryoneElse: a stranger, the identity of another VFS, a holder of a read or write
// clause for the VFS are refused, and the field is unchanged.
func TestSetEvaluatorRefusesEveryoneElse(t *testing.T) {
	f := newManageFixture(t)
	vfs, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	createVFS(t, f.mod, vfs)
	createVFS(t, f.mod, other)
	if err := f.mod.SetEvaluator(vfs, testEndpoint); err != nil {
		t.Fatal(err)
	}

	reader, writer := astral.GenerateIdentity(), astral.GenerateIdentity()
	f.auth.grant(reader, &auth.Clause{Type: astral.String8(vfsapi.ReadAction{}.ObjectType())})
	f.auth.grant(writer, &auth.Clause{Type: astral.String8(vfsapi.WriteAction{}.ObjectType())})

	callers := map[string]*astral.Identity{
		"stranger": astral.GenerateIdentity(), "other vfs": other,
		"reader": reader, "writer": writer,
	}
	for name, caller := range callers {
		t.Run(name, func(t *testing.T) {
			manageExpectError(t, f.setEvaluator(t, caller, vfs, "", ""), vfsapi.ErrNotPermitted)
		})
	}

	if got := evaluatorOf(t, f.mod, vfs); got != testEndpoint {
		t.Fatalf("a refused caller changed the evaluator to %q", got)
	}
}

// TestSetEvaluatorRefusesTheNetwork: a query from the network is refused for every caller, the VFS identity
// included.
func TestSetEvaluatorRefusesTheNetwork(t *testing.T) {
	f := newManageFixture(t)
	vfs := astral.GenerateIdentity()
	createVFS(t, f.mod, vfs)

	callers := map[string]*astral.Identity{"vfs": vfs, "user": f.user, "node": f.mod.identity, "holder": f.holder}
	for name, caller := range callers {
		t.Run(name, func(t *testing.T) {
			manageExpectError(t, f.setEvaluator(t, caller, vfs, testEndpoint, astral.OriginNetwork), vfsapi.ErrNotPermitted)
		})
	}

	if got := evaluatorOf(t, f.mod, vfs); got != "" {
		t.Fatalf("a query from the network set the evaluator to %q", got)
	}
}

// TestSetEvaluatorRefusesAnEndpointOfAnotherForm: an endpoint that is not astral://<identity-or-alias>:vfs.authorize
// answers invalid endpoint and leaves the field unchanged.
func TestSetEvaluatorRefusesAnEndpointOfAnotherForm(t *testing.T) {
	f := newManageFixture(t)
	vfs := astral.GenerateIdentity()
	createVFS(t, f.mod, vfs)
	manageExpect[*astral.Ack](t, f.setEvaluator(t, vfs, vfs, testEndpoint, ""))

	for _, endpoint := range badEndpoints(vfs.String()) {
		manageExpectError(t, f.setEvaluator(t, vfs, vfs, endpoint, ""), vfsapi.ErrInvalidEndpoint)
		if got := evaluatorOf(t, f.mod, vfs); got != testEndpoint {
			t.Fatalf("%.40q changed the evaluator to %q", endpoint, got)
		}
	}

	for _, endpoint := range []string{"astral://" + f.user.String() + ":vfs.authorize", "astral://localnode:vfs.authorize"} {
		manageExpect[*astral.Ack](t, f.setEvaluator(t, vfs, vfs, endpoint, ""))
		if got := evaluatorOf(t, f.mod, vfs); got != endpoint {
			t.Fatalf("stored %q, want %q", got, endpoint)
		}
	}
}

// TestSetEvaluatorActsOnAnIdentityWithoutAVFS: criterion 2. A stranger is refused; the identity itself sets its
// evaluator, and a holder of the manage action names any op for it, though it has no VFS. Neither creates a VFS. The
// zero identity answers not permitted.
func TestSetEvaluatorActsOnAnIdentityWithoutAVFS(t *testing.T) {
	f := newManageFixture(t)
	id := astral.GenerateIdentity()

	manageExpectError(t, f.setEvaluator(t, astral.GenerateIdentity(), id, testEndpoint, ""), vfsapi.ErrNotPermitted)
	if got := evaluatorOf(t, f.mod, id); got != "" {
		t.Fatalf("a stranger set the evaluator to %q", got)
	}

	manageExpect[*astral.Ack](t, f.setEvaluator(t, id, id, testEndpoint, ""))
	if got := evaluatorOf(t, f.mod, id); got != testEndpoint {
		t.Fatalf("the identity set the evaluator to %q, want %q", got, testEndpoint)
	}

	const anyOp = "astral://localnode:vfs.statfs"
	manageExpect[*astral.Ack](t, f.setEvaluator(t, f.holder, id, anyOp, ""))
	if got := evaluatorOf(t, f.mod, id); got != anyOp {
		t.Fatalf("the holder set the evaluator to %q, want %q", got, anyOp)
	}
	if n, err := f.mod.db.countVolumes(id); err != nil || n != 0 {
		t.Fatalf("vfs.set_evaluator left %d VFSes, %v; want none", n, err)
	}

	zero := &astral.Identity{}
	for _, caller := range []*astral.Identity{f.mod.identity, f.user, f.holder} {
		manageExpectError(t, f.setEvaluator(t, caller, zero, testEndpoint, ""), vfsapi.ErrNotPermitted)
	}
}

// TestSetEvaluatorOpRule: an administrator names any op of any identity; the VFS identity names vfs.authorize of
// any identity or any op of itself, and is refused another identity's other op.
func TestSetEvaluatorOpRule(t *testing.T) {
	f := newManageFixture(t)
	vfs, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	createVFS(t, f.mod, vfs)

	for _, endpoint := range []string{
		"astral://" + other.String() + ":vfs.authorize",
		"astral://" + vfs.String() + ":app.check",
	} {
		manageExpect[*astral.Ack](t, f.setEvaluator(t, vfs, vfs, endpoint, ""))
	}
	manageExpectError(t, f.setEvaluator(t, vfs, vfs, "astral://"+other.String()+":app.check", ""), vfsapi.ErrNotPermitted)

	for name, caller := range map[string]*astral.Identity{"user": f.user, "holder": f.holder} {
		endpoint := "astral://" + other.String() + ":app.check"
		manageExpect[*astral.Ack](t, f.setEvaluator(t, caller, vfs, endpoint, ""))
		if got := evaluatorOf(t, f.mod, vfs); got != endpoint {
			t.Fatalf("%v set the evaluator to %q", name, got)
		}
	}
}
