package apphost

import (
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	serveAppsType     = auth.ServeAppsAction{}.ObjectType()
	useBlueprintsType = auth.UseBlueprintsAction{}.ObjectType()
)

// newServeApps builds the ServeApps action of actor.
func newServeApps(actor *astral.Identity) *auth.ServeAppsAction {
	return &auth.ServeAppsAction{Action: auth.NewAction(actor)}
}

// newUseBlueprints builds the UseBlueprints action of actor.
func newUseBlueprints(actor *astral.Identity) *auth.UseBlueprintsAction {
	return &auth.UseBlueprintsAction{Action: auth.NewAction(actor)}
}

// hostingActions builds each hosting action for actor.
func hostingActions(actor *astral.Identity) []auth.ActionObject {
	return []auth.ActionObject{newServeApps(actor), newUseBlueprints(actor)}
}

// hostingVerifier accepts every signature. Signature checks are the auth
// module's concern; these tests cover which contracts the walk honours.
//
// note: the embedded nil interface panics on any other method.
type hostingVerifier struct{ cryptomod.Module }

func (hostingVerifier) Verify(*crypto.PublicKey, *crypto.Signature, crypto.SignableTextObject) error {
	return nil
}

// hostingAuthority returns a module on node self over the real auth module,
// the one that walks chains on a node, with no handler of apphost registered.
func hostingAuthority(t *testing.T, self *astral.Identity) (*authsrc.Module, *Module) {
	t.Helper()

	// why silent: an index lookup of a new contract logs "record not found".
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// note: every connection to :memory: opens its own database, so the pool
	// holds one.
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	l := log.New(self)
	l.SetFilter(func(*log.Entry) bool { return false })

	node := &serveAppsNode{id: self}
	loaded, err := authsrc.Loader{}.Load(node, vfsAssets{db: gdb}, l)
	if err != nil {
		t.Fatalf("load auth: %v", err)
	}
	authority := loaded.(*authsrc.Module)
	authority.Crypto = hostingVerifier{}

	return authority, &Module{Deps: Deps{Auth: authority}, node: node, log: l}
}

// hostingWalk is hostingAuthority with apphost's handlers registered as the
// node registers them.
func hostingWalk(t *testing.T, self *astral.Identity) (*authsrc.Module, *Module) {
	t.Helper()

	authority, mod := hostingAuthority(t, self)
	mod.addAuthorizers()
	return authority, mod
}

// indexContract indexes an unexpired issuer→subject contract with one
// undelegable permit for each action.
func indexContract(t *testing.T, authority authmod.Module, issuer, subject *astral.Identity, actions ...string) {
	t.Helper()

	var permits []*auth.Permit
	for _, a := range actions {
		permits = append(permits, &auth.Permit{Action: astral.String8(a)})
	}

	sig := &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16("unchecked")}
	sc := &auth.SignedContract{
		Contract: &auth.Contract{
			Issuer:    issuer,
			Subject:   subject,
			Permits:   permits,
			ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
		},
		IssuerSig:  sig,
		SubjectSig: sig,
	}

	if err := authority.IndexContract(astral.NewContext(nil), sc); err != nil {
		t.Fatalf("index contract: %v", err)
	}
}

// TestHostedAppMayServeApps is the registration's hosted_app contract alone,
// with no permit contract: the app installs its own handler on its host, and
// loses ServeApps with the hosted_app contract when
// apphost.withdraw_hosted_app takes it back.
func TestHostedAppMayServeApps(t *testing.T) {
	self, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := hostingWalk(t, self)
	indexContract(t, authority, self, app, hostedAppType)
	w := newRecordingWriter()

	err := route(t, mod.OpRegisterHandler, app, "apphost.register_handler?endpoint=tcp:127.0.0.1:9001&token=a3f1c2d4e5b6f708", w)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	awaitServeAppsClose(t, w)

	handlers := mod.ipcHandlers.Clone()
	if len(handlers) != 1 || !handlers[0].Identity.IsEqual(app) {
		t.Fatalf("apphost.register_handler installed %d handlers for a hosted app; want 1 for %v", len(handlers), app)
	}

	if _, err := authority.WithdrawContractsTo(app, &apphostapi.HostedAppAction{}); err != nil {
		t.Fatalf("withdraw the hosted_app contract: %v", err)
	}
	if authority.Authorize(astral.NewContext(nil), newServeApps(app)) {
		t.Fatal("an app whose hosted_app contract was withdrawn still holds ServeApps")
	}
}

// TestHostedAppMayUseBlueprints: the app holds UseBlueprints on its host
// through the hosted_app contract alone, and an identity the node does not host
// holds nothing.
func TestHostedAppMayUseBlueprints(t *testing.T) {
	self, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := hostingWalk(t, self)
	indexContract(t, authority, self, app, hostedAppType)
	ctx := astral.NewContext(nil)

	if !authority.Authorize(ctx, newUseBlueprints(app)) {
		t.Fatal("an app hosted on this node was refused UseBlueprints")
	}
	if authority.Authorize(ctx, newUseBlueprints(astral.GenerateIdentity())) {
		t.Fatal("an identity this node does not host was allowed UseBlueprints")
	}
}

// TestAppOfAnotherHostRefused: this node must issue the hosted_app contract.
// An app of a sibling, whose hosted_app contract this node indexes for
// routing, an identity this node issued a contract with no hosted_app permit,
// and an app that issued this node a hosted_app contract, in the old relay
// direction, hold neither hosting action here.
func TestAppOfAnotherHostRefused(t *testing.T) {
	self, sibling := astral.GenerateIdentity(), astral.GenerateIdentity()
	siblingApp, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := hostingWalk(t, self)
	reversed := astral.GenerateIdentity()
	indexContract(t, authority, sibling, siblingApp, hostedAppType)
	indexContract(t, authority, self, other, serveAppsType)
	indexContract(t, authority, reversed, self, hostedAppType)
	ctx := astral.NewContext(nil)

	for name, actor := range map[string]*astral.Identity{
		"an app hosted on a sibling":         siblingApp,
		"a contract with no hosted_app":      other,
		"a hosted_app contract to this node": reversed,
	} {
		for _, action := range hostingActions(actor) {
			if authority.Authorize(ctx, action) {
				t.Errorf("%s was allowed %v", name, action.ObjectType())
			}
		}
	}
}

// TestHostingPermitsNotPassedAlongChain: a hosted app that signs both hosting
// permits to another identity hands on nothing, because the handlers answer
// for the caller alone. The control registers the same handlers without
// NodeLocal and lets the chain through, so the refusal is NodeLocal's.
func TestHostingPermitsNotPassedAlongChain(t *testing.T) {
	self, app, delegate := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	ctx := astral.NewContext(nil)

	authority, _ := hostingWalk(t, self)
	indexContract(t, authority, self, app, hostedAppType)
	indexContract(t, authority, app, delegate, serveAppsType, useBlueprintsType)

	for _, action := range hostingActions(delegate) {
		if authority.Authorize(ctx, action) {
			t.Errorf("a contract from a hosted app passed on %v", action.ObjectType())
		}
	}

	control, mod := hostingAuthority(t, self)
	control.Add(
		authmod.Func[*auth.ServeAppsAction](mod.AuthorizeServeApps),
		authmod.Func[*auth.UseBlueprintsAction](mod.AuthorizeUseBlueprints),
	)
	indexContract(t, control, self, app, hostedAppType)
	indexContract(t, control, app, delegate, serveAppsType, useBlueprintsType)

	for _, action := range hostingActions(delegate) {
		if !control.Authorize(ctx, action) {
			t.Errorf("control: the chain did not reach %v without NodeLocal", action.ObjectType())
		}
	}
}

// TestHostedAppRuleNeverAnswersForTheApp: the hosted_app root rule allows only
// once the walk, which starts at the app, reaches Host as the issuer of the
// app's hosted_app contract (child 10). It never answers for the app itself,
// even when the app names itself as Host, and the app cannot pass the
// contract on: an identity the app issues a hosted_app contract is not hosted
// by this node.
// note: the rule itself lets any issuer host its subject; which hosted_app
// contracts the index holds is the index guard's (mod/user admitToIndex).
func TestHostedAppRuleNeverAnswersForTheApp(t *testing.T) {
	self, app, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := hostingWalk(t, self)
	indexContract(t, authority, self, app, hostedAppType)
	indexContract(t, authority, app, other, hostedAppType)
	ctx := astral.NewContext(nil)
	hostedBy := func(actor, host *astral.Identity) bool {
		return authority.Authorize(ctx, &apphostapi.HostedAppAction{Action: auth.NewAction(actor), Host: host})
	}

	if !hostedBy(app, self) {
		t.Fatal("this node does not host the app it issued a hosted_app contract")
	}
	for name, c := range map[string]struct{ actor, host *astral.Identity }{
		"the app as its own host":          {app, app},
		"the app hosted by another node":   {app, astral.GenerateIdentity()},
		"the app's subject hosted by node": {other, self},
		"a zero host":                      {app, &astral.Identity{}},
		"this node as an app of itself":    {self, self},
	} {
		if hostedBy(c.actor, c.host) {
			t.Errorf("%s: allowed", name)
		}
	}
}
