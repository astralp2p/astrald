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
	"github.com/astralp2p/astral-go/api/tree"
	treeclient "github.com/astralp2p/astral-go/api/tree/client"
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

// TestManagerRootsNoVFSRead: the sys manager's vfs.read_action row is a Func
// row, so it answers for the manager alone, and an app the manager contracts
// to reads no VFS, as an app another app contracts to reads none.
func TestManagerRootsNoVFSRead(t *testing.T) {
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

	if !authority.Authorize(ctx, &vfs.ReadAction{Check: auth.NewCheck(token.Identity), VFSID: vfsID}) {
		t.Fatalf("the manager reading a VFS: refused; want permitted")
	}
	if authority.Authorize(ctx, &vfs.ReadAction{Check: auth.NewCheck(viaManager), VFSID: vfsID}) {
		t.Fatalf("an app the manager contracts to for vfs.read_action: permitted; want refused")
	}
	if authority.Authorize(ctx, &vfs.ReadAction{Check: auth.NewCheck(viaStranger), VFSID: vfsID}) {
		t.Fatalf("an app another app contracts to for vfs.read_action: permitted; want refused")
	}
}

// TestManagerRegistersASignerOnlyWhileUnclaimed: the manager may bind a
// signer on the unclaimed node, and no more once the node is claimed; an app
// the manager contracts to may never, since the manager's row is a Func row.
func TestManagerRegistersASignerOnlyWhileUnclaimed(t *testing.T) {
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
	asksToBind := func(actor *astral.Identity) bool {
		return authority.Authorize(ctx, &auth.RegisterSignerAction{Check: auth.NewCheck(actor), Key: secp256k1api.PublicKey(secp256k1api.New())})
	}
	if !asksToBind(token.Identity) {
		t.Fatalf("the manager asking for register_signer_action on the unclaimed node: refused; want permitted")
	}
	if asksToBind(app) {
		t.Fatalf("an app the manager contracts to for register_signer_action: permitted; want refused")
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

	if asksToBind(token.Identity) {
		t.Fatalf("the manager asking for register_signer_action on the claimed node: permitted; want refused")
	}
}

// treeSetAs runs tree.set of a string at path on n as caller and returns the refusal it answers, or nil on an ack.
func treeSetAs(ctx *astral.Context, n *nodetest.Node, caller *astral.Identity, path string) error {
	client := treeclient.New(n.Identity(), core.NewClientAs(n.Node, caller))
	node, err := client.Root().Create(ctx, path)
	if err != nil {
		return err
	}
	return node.Set(ctx, astral.NewString8("x"))
}

// TestManagerContractGrantsNoTreeWrite: the sys manager writes the tree as
// itself, and an app it contracts to for tree.write_action does not, since
// the manager's row answers only for the manager.
func TestManagerContractGrantsNoTreeWrite(t *testing.T) {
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
	grant(t, ctx, authority, token.Identity, app, tree.WriteAction{}.ObjectType(), nil)

	if err = treeSetAs(ctx, n, token.Identity, "by_manager"); err != nil {
		t.Fatalf("tree.set as the manager: %v", err)
	}
	requireNotPermitted(t, "tree.set as the subject of the manager's contract", treeSetAs(ctx, n, app, "by_app"))
}
