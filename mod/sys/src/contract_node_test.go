package sys_test

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	cryptoclient "github.com/astralp2p/astral-go/api/crypto/client"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/sys"
	sysclient "github.com/astralp2p/astral-go/api/sys/client"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// heldIdentity is an app the node hosts, so it holds the app's key.
func heldIdentity(t *testing.T, ctx *astral.Context, n *nodetest.Node) *astral.Identity {
	t.Helper()
	token, err := n.Modules().Find("apphost").(apphostmod.Module).ProvisionApp(ctx, nil)
	if err != nil {
		t.Fatalf("provision app: %v", err)
	}
	return token.Identity
}

// grant indexes an issuer to subject contract that carries one clause, signed
// by the node, which holds both keys. A clause with constraints carries them.
func grant(t *testing.T, ctx *astral.Context, authority authmod.Module, issuer, subject *astral.Identity, action string, constraints *astral.Bundle) {
	t.Helper()
	signed := &auth.SignedContract{Contract: &auth.Contract{
		Issuer:    issuer,
		Subject:   subject,
		Clauses:   []*auth.Clause{{Type: astral.String8(action), Constraints: constraints}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}}
	if err := authority.SignContract(ctx, signed); err != nil {
		t.Fatalf("sign %v: %v", action, err)
	}
	if err := authority.IndexContract(ctx, signed); err != nil {
		t.Fatalf("index %v: %v", action, err)
	}
}

// TestManagerPassesVFSReadDownAContract: the walk ends at the sys manager's
// vfs.read_action row for a contract issuer, so an app the manager contracts
// to reads the VFS; an app whose contract issuer is not the manager does not.
func TestManagerPassesVFSReadDownAContract(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	token, err := sysclient.New(n.Identity(), core.NewClientAs(n.Node, n.Identity())).
		RegisterManager(ctx, &sys.RegisterManagerRequest{Name: "manager"})
	if err != nil {
		t.Fatalf("sys.register_manager: %v", err)
	}
	viaManager, stranger, viaStranger := heldIdentity(t, ctx, n), heldIdentity(t, ctx, n), heldIdentity(t, ctx, n)

	vfsID := astral.GenerateIdentity()
	listsVFS := astral.NewBundle()
	if err = listsVFS.Append(vfsID); err != nil {
		t.Fatalf("bundle: %v", err)
	}
	read := vfs.ReadAction{}.ObjectType()
	grant(t, ctx, authority, token.Identity, viaManager, read, listsVFS)
	grant(t, ctx, authority, stranger, viaStranger, read, listsVFS)

	if !authority.Authorize(ctx, &vfs.ReadAction{Action: auth.NewAction(viaManager), VFSID: vfsID}) {
		t.Fatalf("an app the manager contracts to for vfs.read_action: refused; want permitted")
	}
	if authority.Authorize(ctx, &vfs.ReadAction{Action: auth.NewAction(viaStranger), VFSID: vfsID}) {
		t.Fatalf("an app another app contracts to for vfs.read_action: permitted; want refused")
	}
}

// TestManagerPassesRegisterSignerDownAContractWhileUnclaimed: an app the
// manager contracts to may bind a signer on the unclaimed node, and no more
// once the node is claimed.
func TestManagerPassesRegisterSignerDownAContractWhileUnclaimed(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	token, err := sysclient.New(n.Identity(), core.NewClientAs(n.Node, n.Identity())).
		RegisterManager(ctx, &sys.RegisterManagerRequest{Name: "manager"})
	if err != nil {
		t.Fatalf("sys.register_manager: %v", err)
	}
	app := heldIdentity(t, ctx, n)
	grant(t, ctx, authority, token.Identity, app, auth.RegisterSignerAction{}.ObjectType(), nil)
	asksToBind := func() bool {
		return authority.Authorize(ctx, &auth.RegisterSignerAction{Action: auth.NewAction(app), Key: secp256k1api.PublicKey(secp256k1api.New())})
	}
	if !asksToBind() {
		t.Fatalf("an app the manager contracts to for register_signer_action on the unclaimed node: refused; want permitted")
	}

	manager := core.NewClientAs(n.Node, token.Identity)
	signer := &hashSigner{key: secp256k1api.New()}
	userKey := secp256k1api.PublicKey(signer.key)
	binding, err := cryptoclient.New(n.Identity(), manager).
		RegisterSigner(ctx, []*crypto.SignerKey{{Key: userKey, Scheme: crypto.SchemeASN1}}, signer)
	if err != nil {
		t.Fatalf("the manager binds the user key: %v", err)
	}
	defer binding.Close()
	if _, err = bootstrapWithKey(ctx, manager, n.Identity(), secp256k1api.Identity(userKey)); err != nil {
		t.Fatalf("user.bootstrap with the key: %v", err)
	}

	if asksToBind() {
		t.Fatalf("an app the manager contracts to for register_signer_action on the claimed node: permitted; want refused")
	}
}
