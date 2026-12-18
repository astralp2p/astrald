package sys

import (
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/api/mcp"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type managerRow struct {
	name  string
	local bool
	of    func(actor *astral.Identity) authapi.ActionObject
}

var managerRows = []managerRow{
	{"user.claim_node", true, func(a *astral.Identity) authapi.ActionObject {
		return &user.ClaimNodeAction{Check: authapi.NewCheck(a)}
	}},
	{"user.file_expel_request", false, func(a *astral.Identity) authapi.ActionObject {
		return &user.FileExpelRequestAction{Check: authapi.NewCheck(a)}
	}},
	{"user.answer_request", true, func(a *astral.Identity) authapi.ActionObject {
		return &user.AnswerRequestAction{Action: authapi.NewAction(a)}
	}},
	{"user.manage_mnemonic", true, func(a *astral.Identity) authapi.ActionObject {
		return &user.ManageMnemonicAction{Check: authapi.NewCheck(a)}
	}},
	{"tree.write", false, func(a *astral.Identity) authapi.ActionObject {
		return &tree.WriteAction{Check: authapi.NewCheck(a)}
	}},
	{"dir.set_alias", false, func(a *astral.Identity) authapi.ActionObject {
		return &dir.SetAliasAction{Check: authapi.NewCheck(a)}
	}},
	{"vfs.manage", false, func(a *astral.Identity) authapi.ActionObject {
		return &vfs.ManageAction{Action: authapi.NewAction(a)}
	}},
	{"vfs.read", false, func(a *astral.Identity) authapi.ActionObject {
		return &vfs.ReadAction{Action: authapi.NewAction(a), VFSID: astral.GenerateIdentity()}
	}},
	{"apphost.manage_token", true, func(a *astral.Identity) authapi.ActionObject {
		return &apphost.ManageTokenAction{Check: authapi.NewCheck(a)}
	}},
	{"apphost.manage_handler", true, func(a *astral.Identity) authapi.ActionObject {
		return &apphost.ManageHandlerAction{Check: authapi.NewCheck(a)}
	}},
	{"apphost.cancel_query", true, func(a *astral.Identity) authapi.ActionObject {
		return &apphost.CancelQueryAction{Check: authapi.NewCheck(a)}
	}},
	{"mcp.manage_agent", true, func(a *astral.Identity) authapi.ActionObject {
		return &mcp.ManageAgentAction{Check: authapi.NewCheck(a)}
	}},
	{"messaging.manage_mailbox", true, func(a *astral.Identity) authapi.ActionObject {
		return &messaging.ManageMailboxAction{Check: authapi.NewCheck(a)}
	}},
	{"auth.manage_authorizer", true, func(a *astral.Identity) authapi.ActionObject {
		return &authapi.ManageAuthorizerAction{Check: authapi.NewCheck(a)}
	}},
}

func registerSigner(actor *astral.Identity) *authapi.RegisterSignerAction {
	return &authapi.RegisterSignerAction{Action: authapi.NewAction(actor), Key: secp256k1.PublicKey(secp256k1.New())}
}

func holds(mod *Module, ctx *astral.Context, a authapi.ActionObject) bool {
	for _, h := range mod.Authorizers() {
		if h.ActionType() == a.ObjectType() && h.Authorize(ctx, a) {
			return true
		}
	}
	return false
}

func queryFrom(origin string) *astral.Context {
	return authmod.WithQueryOrigin(astral.NewContext(nil), origin)
}

func TestManagerPassesEachRow(t *testing.T) {
	manager, other := astral.GenerateIdentity(), astral.GenerateIdentity()

	for _, row := range managerRows {
		t.Run(row.name, func(t *testing.T) {
			mod, _, u := freshModule()
			local := queryFrom(astral.OriginLocal)

			if holds(mod, local, row.of(manager)) {
				t.Fatal("a node without a manager granted the action")
			}

			mod.appointment.Manager.Set(astral.NewContext(nil), manager)
			if !holds(mod, local, row.of(manager)) {
				t.Fatal("the manager is refused on a local query")
			}
			if holds(mod, local, row.of(other)) || holds(mod, local, row.of(astral.Anyone)) {
				t.Fatal("another identity passes")
			}

			u.id = astral.GenerateIdentity() // claimed
			if !holds(mod, local, row.of(manager)) {
				t.Fatal("the manager is refused on a claimed node")
			}
			if holds(mod, local, row.of(u.id)) {
				t.Fatal("the user passes through sys")
			}

			successor := astral.GenerateIdentity()
			mod.appointment.Manager.Set(astral.NewContext(nil), successor)
			if holds(mod, local, row.of(manager)) || !holds(mod, local, row.of(successor)) {
				t.Fatal("the appointment did not move to the new manager")
			}
		})
	}
}

func TestManagerIsRefusedLocalRowsOnOtherQueries(t *testing.T) {
	manager := astral.GenerateIdentity()

	for _, row := range managerRows {
		for _, origin := range []string{astral.OriginLocal, "", astral.OriginNetwork, astral.OriginMCP, "unmarked"} {
			t.Run(row.name+"/"+origin, func(t *testing.T) {
				mod, _, _ := freshModule()
				mod.appointment.Manager.Set(astral.NewContext(nil), manager)

				ctx := queryFrom(origin)
				if origin == "unmarked" {
					ctx = astral.NewContext(nil)
				}
				want := !row.local || origin == astral.OriginLocal || origin == ""
				if got := holds(mod, ctx, row.of(manager)); got != want {
					t.Fatalf("manager from origin %q: %v; want %v", origin, got, want)
				}
			})
		}
	}
}

func TestManagerRegistersASignerOnlyWhileUnclaimed(t *testing.T) {
	ctx := astral.NewContext(nil)
	mod, _, u := freshModule()
	manager := astral.GenerateIdentity()

	if holds(mod, ctx, registerSigner(manager)) {
		t.Fatal("a node without a manager granted the action")
	}

	mod.appointment.Manager.Set(ctx, manager)
	if !holds(mod, ctx, registerSigner(manager)) {
		t.Fatal("the manager of an unclaimed node is refused")
	}
	if holds(mod, ctx, registerSigner(astral.GenerateIdentity())) || holds(mod, ctx, registerSigner(astral.Anyone)) {
		t.Fatal("another identity passes")
	}

	u.id = astral.GenerateIdentity() // claimed
	if holds(mod, ctx, registerSigner(manager)) || holds(mod, ctx, registerSigner(u.id)) {
		t.Fatal("a signer is registered on a claimed node")
	}

	u.id, u.owned = nil, true // the claim ended
	if !holds(mod, ctx, registerSigner(manager)) {
		t.Fatal("the manager is refused after the claim ended")
	}
}

func sudo(actor, as *astral.Identity) *shell.SudoAction {
	return &shell.SudoAction{Check: authapi.NewCheck(actor), AsID: as}
}

func TestManagerSudoesAsTheNodeOnLocalQueriesOnly(t *testing.T) {
	manager, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod, _, u := freshModule()
	node := mod.node.Identity()
	local := queryFrom(astral.OriginLocal)

	if holds(mod, local, sudo(manager, node)) {
		t.Fatal("a node without a manager granted sudo")
	}

	mod.appointment.Manager.Set(astral.NewContext(nil), manager)
	if !holds(mod, local, sudo(manager, node)) {
		t.Fatal("the manager is refused sudo as the node on a local query")
	}
	for _, origin := range []string{astral.OriginNetwork, astral.OriginMCP} {
		if holds(mod, queryFrom(origin), sudo(manager, node)) {
			t.Fatalf("the manager passes sudo as the node from origin %q", origin)
		}
	}
	if holds(mod, astral.NewContext(nil), sudo(manager, node)) {
		t.Fatal("the manager passes sudo as the node on an unmarked context")
	}
	for name, as := range map[string]*astral.Identity{"another identity": other, "the manager": manager, "nobody": nil, "anyone": astral.Anyone} {
		if holds(mod, local, sudo(manager, as)) {
			t.Fatalf("the manager passes sudo as %v", name)
		}
	}
	if holds(mod, local, sudo(other, node)) || holds(mod, local, sudo(node, node)) || holds(mod, local, sudo(astral.Anyone, node)) {
		t.Fatal("an identity that is not the manager passes sudo as the node")
	}

	u.id = astral.GenerateIdentity() // claimed
	if !holds(mod, local, sudo(manager, node)) {
		t.Fatal("the manager is refused sudo as the node on a claimed node")
	}
	if holds(mod, local, sudo(u.id, node)) {
		t.Fatal("the user passes sudo through sys")
	}
}
