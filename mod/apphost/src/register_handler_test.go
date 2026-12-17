package apphost

import (
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/mod/objects"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// serveAppsOp is one row of the RegisterHandlerAction surface in mod/apphost: the op, a
// query that binds its required arguments, and a count of what it installed.
type serveAppsOp struct {
	name      string
	op        func(*Module) any
	args      string
	installed func(*Module) int
}

func serveAppsOps() []serveAppsOp {
	return []serveAppsOp{
		{
			name:      "apphost.register_handler",
			op:        func(m *Module) any { return m.OpRegisterHandler },
			args:      "?endpoint=tcp:127.0.0.1:9001&token=a3f1c2d4e5b6f708",
			installed: func(m *Module) int { return len(m.ipcHandlers.Clone()) },
		},
	}
}

// routeServeAppsFromNetwork is route for a query that arrived over a link.
func routeServeAppsFromNetwork(t *testing.T, fn any, caller *astral.Identity, queryString string, w io.WriteCloser) error {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	q := astral.Launch(query.New(caller, caller, queryString, nil))
	q.Extra.Set("origin", astral.OriginNetwork)

	_, err = op.RouteQuery(ctx, q, w)
	return err
}

// awaitServeAppsClose waits for the op to close the caller's connection, which
// it does on return.
func awaitServeAppsClose(t *testing.T, w *recordingWriter) {
	t.Helper()

	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the caller's connection")
	}
}

// TestRegisterHandlerRefusesCallerWithoutPermits: every hosting op must ask before it acts, and must reject when
// the answer is no.
//
// The module is a bare struct holding only the auth dependency and the node. An op that
// reached past its authorization check writes an ack or panics on a nil field,
// so "installs nothing" is enforced by the byte count as well as the handler
// count.
func TestRegisterHandlerRefusesCallerWithoutPermits(t *testing.T) {
	caller := astral.GenerateIdentity()

	for _, op := range serveAppsOps() {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority}, node: &serveAppsNode{id: astral.GenerateIdentity()}}
			w := newRecordingWriter()

			err := route(t, op.op(mod), caller, op.name+op.args, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), authapi.ErrNotPermitted.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}

			actions := authority.recorded()
			if len(actions) != 1 {
				t.Fatalf("%s made %d authorization calls; want exactly 1", op.name, len(actions))
			}

			action, ok := actions[0].(*apphost.RegisterHandlerAction)
			if !ok {
				t.Fatalf("%s named %q; want %q", op.name, actions[0].ObjectType(), apphost.RegisterHandlerAction{}.ObjectType())
			}

			if !action.Actor().IsEqual(caller) {
				t.Fatalf("%s named actor %v; want the caller %v", op.name, action.Actor(), caller)
			}

			if n := op.installed(mod); n != 0 {
				t.Fatalf("%s installed %d handlers for a refused caller; want none", op.name, n)
			}
		})
	}
}

// TestRegisterHandlerKeepsTheNetworkOriginRefusal: a network caller is rejected before any authorization is asked,
// so no grant or contract lets a remote identity host on this node.
func TestRegisterHandlerKeepsTheNetworkOriginRefusal(t *testing.T) {
	caller := astral.GenerateIdentity()

	for _, op := range serveAppsOps() {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: true}
			mod := &Module{Deps: Deps{Auth: authority}}
			w := newRecordingWriter()

			err := routeServeAppsFromNetwork(t, op.op(mod), caller, op.name+op.args, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}

			if n := len(authority.recorded()); n != 0 {
				t.Fatalf("%s made %d authorization calls for a network caller; want none", op.name, n)
			}

			if n := op.installed(mod); n != 0 {
				t.Fatalf("%s installed %d handlers for a network caller; want none", op.name, n)
			}
		})
	}
}

// TestRegisterHandlerInstallsForTheCaller covers the granted path: the
// refusal table would still pass against an op that refuses unconditionally.
// The handler answers for the caller, never for an identity the query names.
func TestRegisterHandlerInstallsForTheCaller(t *testing.T) {
	authority := &recordingAuth{verdict: true}
	mod := &Module{Deps: Deps{Auth: authority}, node: &serveAppsNode{id: astral.GenerateIdentity()}, log: log.New(nil)}
	caller := astral.GenerateIdentity()
	w := newRecordingWriter()
	op := serveAppsOps()[0]

	if err := route(t, op.op(mod), caller, op.name+op.args, w); err != nil {
		t.Fatalf("%s refused an authorized caller: %v", op.name, err)
	}
	awaitServeAppsClose(t, w)

	if w.written() == 0 {
		t.Fatalf("%s sent no ack to an authorized caller", op.name)
	}

	handlers := mod.ipcHandlers.Clone()
	if len(handlers) != 1 {
		t.Fatalf("%s installed %d handlers; want 1", op.name, len(handlers))
	}

	if !handlers[0].Identity.IsEqual(caller) {
		t.Fatalf("%s installed a handler for %v; want the caller %v", op.name, handlers[0].Identity, caller)
	}
}

// TestRegisterHandlerRefusesTheNode: this node's identity, which a caller-less local query runs as, is refused
// whatever the authority answers, and nothing is asked or installed.
func TestRegisterHandlerRefusesTheNode(t *testing.T) {
	authority := &recordingAuth{verdict: true}
	node := astral.GenerateIdentity()
	mod := &Module{Deps: Deps{Auth: authority}, node: &serveAppsNode{id: node}, log: log.New(nil)}
	w := newRecordingWriter()
	op := serveAppsOps()[0]

	if err := route(t, op.op(mod), node, op.name+op.args, w); err != nil {
		t.Fatalf("route: %v", err)
	}
	if got, want := w.refusal(t), authapi.ErrNotPermitted.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if n := len(authority.recorded()); n != 0 {
		t.Fatalf("%s made %d authorization calls for the node; want none", op.name, n)
	}
	if n := op.installed(mod); n != 0 {
		t.Fatalf("%s installed %d handlers for the node; want none", op.name, n)
	}
}

// registerService sends one register_service_msg for host from a guest
// authenticated as guestID and returns the host's reply. A handler it installs
// lives until the test ends.
func registerService(t *testing.T, mod *Module, guestID, host *astral.Identity) astral.Object {
	t.Helper()

	srvConn, cliConn := net.Pipe()
	t.Cleanup(func() { srvConn.Close(); cliConn.Close() })

	guest := NewGuestFromChannel(mod, channel.New(srvConn, channel.WithLockedWrites()), srvConn, ModeBinary)
	guest.guestID = guestID

	ctx, cancel := astral.NewContext(nil).WithCancel()
	t.Cleanup(cancel)

	done := make(chan error, 1)
	go func() {
		done <- guest.onRegisterServiceMsg(ctx, &apphost.RegisterServiceMsg{Identity: host})
	}()

	reply, err := channel.New(cliConn).Receive()
	if err != nil {
		t.Fatalf("receive the reply to register_service_msg: %v", err)
	}

	if err := <-done; err != nil {
		t.Fatalf("register_service_msg: %v", err)
	}

	return reply
}

// TestRegisterServiceRefusesAHostWithoutPermits holds the WebSocket
// hosting path to the op's bar: an authenticated guest hosting as itself is
// denied without RegisterHandlerAction, and no handler is installed.
func TestRegisterServiceRefusesAHostWithoutPermits(t *testing.T) {
	authority := &recordingAuth{verdict: false}
	mod := &Module{Deps: Deps{Auth: authority}, node: &serveAppsNode{id: astral.GenerateIdentity()}, log: log.New(nil)}
	host := astral.GenerateIdentity()

	reply := registerService(t, mod, host, host)

	refusal, ok := reply.(*apphost.ErrorMsg)
	if !ok || refusal.Code != apphost.ErrCodeDenied {
		t.Fatalf("register_service_msg answered a host holding no permits with %v; want error_msg{%v}", reply.ObjectType(), apphost.ErrCodeDenied)
	}

	actions := authority.recorded()
	if len(actions) != 1 {
		t.Fatalf("register_service_msg made %d authorization calls; want exactly 1", len(actions))
	}

	action, ok := actions[0].(*apphost.RegisterHandlerAction)
	if !ok {
		t.Fatalf("register_service_msg named %q; want %q", actions[0].ObjectType(), apphost.RegisterHandlerAction{}.ObjectType())
	}

	if !action.Actor().IsEqual(host) {
		t.Fatalf("register_service_msg named actor %v; want the host %v", action.Actor(), host)
	}

	if n := len(mod.serviceHandlers.Clone()); n != 0 {
		t.Fatalf("register_service_msg installed %d handlers for a refused host; want none", n)
	}
}

// TestRegisterServiceNamesTheHostedIdentity covers the granted sudo
// path: RegisterHandlerAction is asked for the identity the handler answers for, never for
// the guest acting as it.
func TestRegisterServiceNamesTheHostedIdentity(t *testing.T) {
	authority := &recordingAuth{verdict: true}
	mod := &Module{Deps: Deps{Auth: authority}, node: &serveAppsNode{id: astral.GenerateIdentity()}, log: log.New(nil)}
	guestID := astral.GenerateIdentity()
	host := astral.GenerateIdentity()

	reply := registerService(t, mod, guestID, host)

	if _, ok := reply.(*astral.Ack); !ok {
		t.Fatalf("register_service_msg answered an authorized host with %v; want ack", reply.ObjectType())
	}

	actions := authority.recorded()
	if len(actions) != 2 {
		t.Fatalf("register_service_msg made %d authorization calls; want sudo then RegisterHandlerAction", len(actions))
	}

	action, ok := actions[1].(*apphost.RegisterHandlerAction)
	if !ok {
		t.Fatalf("register_service_msg named %q second; want %q", actions[1].ObjectType(), apphost.RegisterHandlerAction{}.ObjectType())
	}

	if !action.Actor().IsEqual(host) {
		t.Fatalf("register_service_msg named actor %v; want the hosted identity %v", action.Actor(), host)
	}

	handlers := mod.serviceHandlers.Clone()
	if len(handlers) != 1 || !handlers[0].Identity.IsEqual(host) {
		t.Fatalf("register_service_msg installed %d handlers; want 1 for %v", len(handlers), host)
	}
}

// TestRegisterServiceRefusesTheNode: a guest registering a service for this node's identity, as itself or through
// sudo, is refused whatever the authority answers, and nothing is asked or installed.
func TestRegisterServiceRefusesTheNode(t *testing.T) {
	node := astral.GenerateIdentity()
	for name, guestID := range map[string]*astral.Identity{"as the node": node, "through sudo": astral.GenerateIdentity()} {
		t.Run(name, func(t *testing.T) {
			authority := &recordingAuth{verdict: true}
			mod := &Module{Deps: Deps{Auth: authority}, node: &serveAppsNode{id: node}, log: log.New(nil)}

			reply := registerService(t, mod, guestID, node)

			if refusal, ok := reply.(*apphost.ErrorMsg); !ok || refusal.Code != apphost.ErrCodeDenied {
				t.Fatalf("register_service_msg for the node answered %v; want error_msg{%v}", reply.ObjectType(), apphost.ErrCodeDenied)
			}
			if n := len(authority.recorded()); n != 0 {
				t.Fatalf("register_service_msg made %d authorization calls for the node; want none", n)
			}
			if n := len(mod.serviceHandlers.Clone()); n != 0 {
				t.Fatalf("register_service_msg installed %d handlers for the node; want none", n)
			}
		})
	}
}

// serveAppsSigner signs and indexes every contract without checking it.
type serveAppsSigner struct{ authmod.Module }

func (serveAppsSigner) SignContract(*astral.Context, *authapi.SignedContract) error { return nil }
func (serveAppsSigner) SignIssuer(*astral.Context, *authapi.SignedContract) (*cryptoapi.Signature, error) {
	return nil, nil
}
func (serveAppsSigner) IndexContract(*astral.Context, *authapi.SignedContract) error { return nil }

// serveAppsKeys accepts every key into the index, and signs every object with
// a signature that no key made.
type serveAppsKeys struct{ cryptomod.Module }

func (serveAppsKeys) AddToIndex(astral.Object) error { return nil }

// PrivateKeyID holds the key of every identity.
func (serveAppsKeys) PrivateKeyID(*cryptoapi.PublicKey) (*astral.ObjectID, error) {
	return &astral.ObjectID{}, nil
}

func (serveAppsKeys) Sign(*astral.Context, *cryptoapi.PublicKey, cryptoapi.SignableTextObject) (*cryptoapi.Signature, error) {
	return &cryptoapi.Signature{Scheme: cryptoapi.SchemeASN1, Data: astral.Bytes16("test")}, nil
}

// serveAppsStore stores every object and keeps none of them.
type serveAppsStore struct{ objects.Module }

func (serveAppsStore) WriteDefault() objects.Repository { return nil }

func (serveAppsStore) Store(*astral.Context, objects.Repository, astral.Object) (*astral.ObjectID, error) {
	return &astral.ObjectID{}, nil
}

// serveAppsNode is an astral.Node that only answers Identity.
type serveAppsNode struct {
	astral.Node
	id *astral.Identity
}

func (n *serveAppsNode) Identity() *astral.Identity { return n.id }

// serveAppsRegistrar is a module that completes apphost.register: tokens
// live in an in-memory database, signing and storing succeed, and an approver
// approves every registration request at once (registrarUser).
func serveAppsRegistrar(t *testing.T) *Module {
	t.Helper()

	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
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

	db := &DB{DB: gdb}
	if err := db.migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	mod := &Module{
		Deps:   Deps{Auth: serveAppsSigner{}, Crypto: serveAppsKeys{}, Objects: serveAppsStore{}, VFS: &recordingVFS{}},
		config: defaultConfig(),
		node:   &serveAppsNode{id: astral.GenerateIdentity()},
		log:    log.New(nil),
		db:     db,
	}
	mod.User = newRegistrarUser(mod)
	return mod
}

// permitSigner records every contract SignIssuer signs: the hosting
// contract.
type permitSigner struct {
	serveAppsSigner
	signed chan *authapi.Contract
}

func (s permitSigner) SignIssuer(_ *astral.Context, sc *authapi.SignedContract) (*cryptoapi.Signature, error) {
	s.signed <- sc.Contract
	return nil, nil
}

// TestRegistrationSignsTheHostingContractAlone: once its request is
// approved, an app that asks for nothing leaves apphost.register with a token
// and its hosting contract alone.
func TestRegistrationSignsTheHostingContractAlone(t *testing.T) {
	mod := serveAppsRegistrar(t)
	signer := permitSigner{signed: make(chan *authapi.Contract, 4)}
	mod.Auth = signer
	w := newRecordingWriter()

	if err := register(t, mod, &apphost.RegisterRequest{}, w); err != nil {
		t.Fatalf("apphost.register refused: %v", err)
	}
	awaitServeAppsClose(t, w)

	var tokens []dbAccessToken
	if err := mod.db.Find(&tokens).Error; err != nil {
		t.Fatalf("list tokens: %v", err)
	}
	if len(tokens) != 1 {
		t.Fatalf("apphost.register issued %d tokens; want 1", len(tokens))
	}
	if len(signer.signed) != 1 {
		t.Fatalf("apphost.register signed %d contracts; want 1", len(signer.signed))
	}
	if got := actions((<-signer.signed).Clauses); !slices.Equal(got, hostingClauses) {
		t.Fatalf("the contract holds %v; want %v", got, hostingClauses)
	}
}

// TestProvisionAppSignsManagerPermitsAsGiven: sys.register_manager passes the
// manager's contract permits through ProvisionApp, which signs them, with the
// Delegation they carry, in the manager's one hosting contract.
func TestProvisionAppSignsManagerPermitsAsGiven(t *testing.T) {
	mod := serveAppsRegistrar(t)
	signer := permitSigner{signed: make(chan *authapi.Contract, 4)}
	mod.Auth = signer

	permit := &authapi.Clause{Type: "mod.auth.admin_network_action", Delegation: 2}
	if _, err := mod.ProvisionApp(astral.NewContext(nil), []*authapi.Clause{permit}, false); err != nil {
		t.Fatalf("ProvisionApp: %v", err)
	}
	if len(signer.signed) != 1 {
		t.Fatalf("ProvisionApp signed %d contracts; want 1", len(signer.signed))
	}
	c := <-signer.signed
	if got, want := actions(c.Clauses), append(slices.Clone(hostingClauses), string(permit.Type)); !slices.Equal(got, want) {
		t.Fatalf("the contract holds %v; want %v", got, want)
	}
	if d := c.Clauses[2].Delegation; d != 2 {
		t.Fatalf("the permit was signed with Delegation %d; want 2", d)
	}
}
