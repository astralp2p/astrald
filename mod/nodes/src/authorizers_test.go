package nodes

import (
	"os"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	apphostsrc "github.com/astralp2p/astrald/mod/apphost/src"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/resources"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// relayVerifier accepts every signature. Signature checks are the auth
// module's concern; these tests cover which contracts admit a relay.
//
// note: the embedded nil interface panics on any other method.
type relayVerifier struct{ cryptomod.Module }

func (relayVerifier) Verify(*crypto.PublicKey, *crypto.Signature, crypto.SignableTextObject) error {
	return nil
}

// relayAssets hands the auth module the test's store and nothing else.
type relayAssets struct{ db *gorm.DB }

var _ assets.Assets = relayAssets{}

func (relayAssets) Res() resources.Resources            { return nil }
func (relayAssets) Read(string) ([]byte, error)         { return nil, os.ErrNotExist }
func (relayAssets) Write(string, []byte) error          { return os.ErrPermission }
func (relayAssets) ReadData(string) ([]byte, error)     { return nil, os.ErrNotExist }
func (relayAssets) WriteData(string, []byte) error      { return os.ErrPermission }
func (relayAssets) LoadYAML(string, interface{}) error  { return resources.ErrNotFound }
func (relayAssets) StoreYAML(string, interface{}) error { return os.ErrPermission }
func (a relayAssets) Database() *gorm.DB                { return a.db }

// relayWalk returns the real auth module of node self with the hosted_app root
// rule registered as apphost registers it (AuthorizeHostedAppIssuer).
func relayWalk(t *testing.T, self *astral.Identity) *authsrc.Module {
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

	loaded, err := authsrc.Loader{}.Load(&identityNode{id: self}, relayAssets{db: gdb}, l)
	if err != nil {
		t.Fatalf("load auth: %v", err)
	}
	authority := loaded.(*authsrc.Module)
	authority.Crypto = relayVerifier{}
	authority.Add(authmod.ChainIssuer(authmod.Func[*apphost.HostedAppAction]((&apphostsrc.Module{}).AuthorizeHostedAppIssuer)))
	return authority
}

// indexRelayContract indexes an unexpired issuer→subject contract with one
// undelegable permit for action.
func indexRelayContract(t *testing.T, authority authmod.Module, issuer, subject *astral.Identity, action string) {
	t.Helper()
	sig := &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16("unchecked")}
	sc := &auth.SignedContract{
		Contract: &auth.Contract{
			Issuer:    issuer,
			Subject:   subject,
			Permits:   []*auth.Permit{{Action: astral.String8(action)}},
			ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
		},
		IssuerSig:  sig,
		SubjectSig: sig,
	}
	if err := authority.IndexContract(astral.NewContext(nil), sc); err != nil {
		t.Fatalf("index contract: %v", err)
	}
}

// TestRelayAdmittedByHostedAppContract: a member's relay for an app is
// admitted when the relayer issued the app a hosted_app contract, and the
// query is delivered as the app (child 10).
func TestRelayAdmittedByHostedAppContract(t *testing.T) {
	self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority := relayWalk(t, self)
	indexRelayContract(t, authority, relayer, app, apphost.HostedAppAction{}.ObjectType())
	mod := graceModule(self, relayer, authority, 0)
	peer, router := graceRelay(t, mod, relayer)

	awaitAdmitted(t, sendRelay(t, peer, app, self), router, app)
}

// TestRelayRefusedWithoutHostedAppContract: a member's relay for an app is
// refused unless the relayer issued that app a hosted_app contract: a contract
// in the old direction, from the app to the relayer, a hosted_app contract of
// another host, and another permit from the relayer each admit nothing.
func TestRelayRefusedWithoutHostedAppContract(t *testing.T) {
	hostedApp := apphost.HostedAppAction{}.ObjectType()
	cases := map[string]func(authority authmod.Module, relayer, app *astral.Identity){
		"no contract": func(authmod.Module, *astral.Identity, *astral.Identity) {},
		"from the app to the relayer": func(authority authmod.Module, relayer, app *astral.Identity) {
			indexRelayContract(t, authority, app, relayer, hostedApp)
		},
		"from another host": func(authority authmod.Module, _, app *astral.Identity) {
			indexRelayContract(t, authority, astral.GenerateIdentity(), app, hostedApp)
		},
		"another permit from the relayer": func(authority authmod.Module, relayer, app *astral.Identity) {
			indexRelayContract(t, authority, relayer, app, auth.ServeAppsAction{}.ObjectType())
		},
	}
	for name, index := range cases {
		t.Run(name, func(t *testing.T) {
			self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
			authority := relayWalk(t, self)
			index(authority, relayer, app)
			mod := graceModule(self, relayer, authority, 0)
			peer, _ := graceRelay(t, mod, relayer)

			awaitRefusal(t, sendRelay(t, peer, app, self))
		})
	}
}
