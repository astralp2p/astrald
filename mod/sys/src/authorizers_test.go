package sys

import (
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func configureNodeState(actor *astral.Identity) *authapi.ConfigureNodeStateAction {
	return &authapi.ConfigureNodeStateAction{Action: authapi.NewAction(actor)}
}

// TestManagerHoldsConfigureNodeState: the manager holds the action in every
// state, a claimed node included; nobody else holds it through sys.
func TestManagerHoldsConfigureNodeState(t *testing.T) {
	ctx := astral.NewContext(nil)
	mod, _, u := freshModule()
	manager := astral.GenerateIdentity()

	if mod.AuthorizeConfigureNodeState(ctx, configureNodeState(manager)) {
		t.Fatal("a node without a manager granted the action")
	}

	mod.appointment.Manager.Set(ctx, manager)
	if !mod.AuthorizeConfigureNodeState(ctx, configureNodeState(manager)) {
		t.Fatal("the manager does not hold the action")
	}

	u.id = astral.GenerateIdentity() // claimed
	if !mod.AuthorizeConfigureNodeState(ctx, configureNodeState(manager)) {
		t.Fatal("the manager lost the action after the claim")
	}
	if mod.AuthorizeConfigureNodeState(ctx, configureNodeState(astral.GenerateIdentity())) {
		t.Fatal("another identity holds the action")
	}
}

func registerSigner(actor *astral.Identity) *authapi.RegisterSignerAction {
	return &authapi.RegisterSignerAction{Action: authapi.NewAction(actor), Key: secp256k1.PublicKey(secp256k1.New())}
}

// TestManagerHoldsRegisterSignerWhileUnclaimed: the manager holds the action
// while the node is unclaimed, and not once the node is claimed; an ended claim
// gives it back, as it gives back user.bootstrap. A node without a manager
// grants it to nobody, and nobody else holds it through sys.
func TestManagerHoldsRegisterSignerWhileUnclaimed(t *testing.T) {
	ctx := astral.NewContext(nil)
	mod, _, u := freshModule()
	manager := astral.GenerateIdentity()

	if mod.AuthorizeRegisterSigner(ctx, registerSigner(manager)) {
		t.Fatal("a node without a manager granted the action")
	}

	mod.appointment.Manager.Set(ctx, manager) // unclaimed
	if !mod.AuthorizeRegisterSigner(ctx, registerSigner(manager)) {
		t.Fatal("the manager of an unclaimed node does not hold the action")
	}
	for _, actor := range []*astral.Identity{astral.GenerateIdentity(), astral.Anyone} {
		if mod.AuthorizeRegisterSigner(ctx, registerSigner(actor)) {
			t.Fatalf("%v holds the action through sys", actor)
		}
	}

	u.id = astral.GenerateIdentity() // claimed
	for _, actor := range []*astral.Identity{manager, u.id} {
		if mod.AuthorizeRegisterSigner(ctx, registerSigner(actor)) {
			t.Fatalf("%v holds the action on a claimed node", actor)
		}
	}

	u.id, u.owned = nil, true // the claim ended
	if !mod.AuthorizeRegisterSigner(ctx, registerSigner(manager)) {
		t.Fatal("the manager does not hold the action after the claim ended")
	}
}

func vfsManage(actor *astral.Identity) *vfs.ManageAction {
	return &vfs.ManageAction{Action: authapi.NewAction(actor)}
}

func vfsRead(actor, vfsID *astral.Identity) *vfs.ReadAction {
	return &vfs.ReadAction{Action: authapi.NewAction(actor), VFSID: vfsID}
}

// TestManagerHoldsVFSManageAndRead: the manager holds the vfs manage action
// and the vfs read action for any VFS, in every state; a node without a
// manager grants neither, and nobody else, the zero identity included, holds
// either through sys. A new appointment moves both to the new manager.
func TestManagerHoldsVFSManageAndRead(t *testing.T) {
	ctx := astral.NewContext(nil)
	mod, _, u := freshModule()
	manager, other, vfsID := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()

	for _, actor := range []*astral.Identity{manager, other, astral.Anyone} {
		if mod.AuthorizeVFSManage(ctx, vfsManage(actor)) || mod.AuthorizeVFSRead(ctx, vfsRead(actor, vfsID)) {
			t.Fatalf("a node without a manager granted %v a vfs action", actor)
		}
	}

	mod.appointment.Manager.Set(ctx, manager)
	for name, vfs := range map[string]*astral.Identity{"another VFS": vfsID, "the manager's VFS": manager, "the zero VFS": astral.Anyone} {
		if !mod.AuthorizeVFSRead(ctx, vfsRead(manager, vfs)) {
			t.Fatalf("the manager does not hold the read action for %v", name)
		}
	}
	if !mod.AuthorizeVFSManage(ctx, vfsManage(manager)) {
		t.Fatal("the manager does not hold the manage action")
	}

	u.id = astral.GenerateIdentity() // claimed
	if !mod.AuthorizeVFSManage(ctx, vfsManage(manager)) || !mod.AuthorizeVFSRead(ctx, vfsRead(manager, vfsID)) {
		t.Fatal("the manager lost a vfs action after the claim")
	}
	for _, actor := range []*astral.Identity{other, u.id, astral.Anyone} {
		if mod.AuthorizeVFSManage(ctx, vfsManage(actor)) || mod.AuthorizeVFSRead(ctx, vfsRead(actor, vfsID)) {
			t.Fatalf("%v holds a vfs action through sys", actor)
		}
	}

	successor := astral.GenerateIdentity()
	mod.appointment.Manager.Set(ctx, successor)
	if mod.AuthorizeVFSManage(ctx, vfsManage(manager)) || mod.AuthorizeVFSRead(ctx, vfsRead(manager, vfsID)) {
		t.Fatal("the former manager keeps a vfs action")
	}
	if !mod.AuthorizeVFSManage(ctx, vfsManage(successor)) || !mod.AuthorizeVFSRead(ctx, vfsRead(successor, vfsID)) {
		t.Fatal("the new manager does not hold the vfs actions")
	}
}

func adminManageApps(actor *astral.Identity) *authapi.AdminManageAppsAction {
	return &authapi.AdminManageAppsAction{Action: authapi.NewAction(actor)}
}

// TestManagerHoldsAdminManageAppsOnLocalQueriesOnly: the appointed manager
// holds admin_manage_apps for a query that originates on this node, and for
// no query from a link or an mcp listener, nor for a context that names no
// origin. Another identity, and the manager of a node without a manager, hold
// it through sys for no query (D134).
func TestManagerHoldsAdminManageAppsOnLocalQueriesOnly(t *testing.T) {
	manager, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	query := func(origin string) *astral.Context {
		return authmod.WithQueryOrigin(astral.NewContext(nil), origin)
	}

	for _, c := range []struct {
		name      string
		appointed bool
		actor     *astral.Identity
		ctx       *astral.Context
		want      bool
	}{
		{"manager, empty origin", true, manager, query(""), true},
		{"manager, local origin", true, manager, query(astral.OriginLocal), true},
		{"manager, network origin", true, manager, query(astral.OriginNetwork), false},
		{"manager, mcp origin", true, manager, query(astral.OriginMCP), false},
		{"manager, unmarked context", true, manager, astral.NewContext(nil), false},
		{"another app, local origin", true, other, query(astral.OriginLocal), false},
		{"no manager appointed", false, manager, query(astral.OriginLocal), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			mod, _, _ := freshModule()
			if c.appointed {
				mod.appointment.Manager.Set(astral.NewContext(nil), manager)
			}
			if got := mod.AuthorizeAdminManageApps(c.ctx, adminManageApps(c.actor)); got != c.want {
				t.Fatalf("admin_manage_apps for %v: %v; want %v", c.name, got, c.want)
			}
		})
	}
}

// TestManagerMayCallAnswerRequestOnLocalQueriesOnly: the appointed manager may
// call user.answer_request for a query that originates on this node, and no
// query from a link or an mcp listener, nor a context that names no origin,
// nor another identity, nor any identity when no manager is appointed.
func TestManagerMayCallAnswerRequestOnLocalQueriesOnly(t *testing.T) {
	manager, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	query := func(origin string) *astral.Context {
		return authmod.WithQueryOrigin(astral.NewContext(nil), origin)
	}

	for _, c := range []struct {
		name      string
		appointed bool
		actor     *astral.Identity
		ctx       *astral.Context
		want      bool
	}{
		{"manager, empty origin", true, manager, query(""), true},
		{"manager, local origin", true, manager, query(astral.OriginLocal), true},
		{"manager, network origin", true, manager, query(astral.OriginNetwork), false},
		{"manager, mcp origin", true, manager, query(astral.OriginMCP), false},
		{"manager, unmarked context", true, manager, astral.NewContext(nil), false},
		{"another app, local origin", true, other, query(astral.OriginLocal), false},
		{"no manager appointed", false, manager, query(astral.OriginLocal), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			mod, _, _ := freshModule()
			if c.appointed {
				mod.appointment.Manager.Set(astral.NewContext(nil), manager)
			}
			a := &user.AnswerRequestAction{Action: authapi.NewAction(c.actor)}
			if got := mod.AuthorizeAnswerRequest(c.ctx, a); got != c.want {
				t.Fatalf("answer_request for %v: %v; want %v", c.name, got, c.want)
			}
		})
	}
}
