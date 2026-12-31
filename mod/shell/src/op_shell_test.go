package shell

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/core/assets"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	"github.com/astralp2p/astrald/mod/dir"
	"github.com/astralp2p/astrald/resources"
	"gorm.io/gorm"
)

// routedNode routes every query to router, standing in for the node's router.
type routedNode struct {
	id     *astral.Identity
	router astral.Router
}

func (n routedNode) Identity() *astral.Identity { return n.id }

func (n routedNode) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	return n.router.RouteQuery(ctx, q, w)
}

// opProbe refuses the network origin the way node ops do (apphost.cancel) and
// acks every other origin.
func opProbe(ctx *astral.Context, q *routing.IncomingQuery) error {
	ch := q.Accept(channel.WithOutputFormat(channel.Text))
	defer ch.Close()

	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}
	return ch.Send(&astral.Ack{})
}

// allowAuth admits every action; only Authorize is called by OpShell.
type allowAuth struct{ authmod.Module }

func (allowAuth) Authorize(*astral.Context, astral.Object) bool { return true }

// probeModule returns a module that admits every caller to shell.shell and
// whose node serves opProbe as "probe".
func probeModule(t *testing.T) *Module {
	t.Helper()

	probe, err := routing.NewOp(opProbe)
	if err != nil {
		t.Fatal(err)
	}
	nodeOps := routing.NewOpRouter()
	if err := nodeOps.AddOp("probe", probe); err != nil {
		t.Fatal(err)
	}

	return &Module{
		Deps: Deps{Auth: allowAuth{}},
		node: routedNode{id: astral.GenerateIdentity(), router: nodeOps},
		log:  log.New(nil),
	}
}

// resolveDir resolves every name to id; only ResolveIdentity is called by
// OpShell.
type resolveDir struct {
	dir.Module
	id *astral.Identity
}

func (d resolveDir) ResolveIdentity(string) (*astral.Identity, error) { return d.id, nil }

// openShell routes a shell.shell query with origin to OpShell, sends script
// and returns everything the session wrote, and the session's prompt. A
// non-nil as opens the session with the as argument naming that identity.
func openShell(t *testing.T, origin string, as *astral.Identity, script string) (out string, prompt string) {
	t.Helper()

	mod := probeModule(t)
	shellOp, err := routing.NewOp(mod.OpShell)
	if err != nil {
		t.Fatal(err)
	}

	caller := astral.GenerateIdentity()
	guest := caller
	var args map[string]string
	if as != nil {
		mod.Deps.Dir = resolveDir{id: as}
		args = map[string]string{"as": as.String()}
		guest = as
	}
	q := astral.Launch(query.New(caller, mod.node.Identity(), "shell.shell", args))
	if origin != "" {
		q.Extra.Set("origin", origin)
	}

	conn, err := query.RouteInFlight(astral.NewContext(nil), shellOp, q)
	if err != nil {
		t.Fatalf("shell.shell = %v, want accepted", err)
	}
	defer conn.Close()

	// why: the session writes its prompt before it reads, so the output is
	// drained while the script is written.
	done := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(conn)
		done <- b
	}()
	go io.WriteString(conn, script)

	select {
	case b := <-done:
		return string(b), (&shell.Prompt{GuestID: guest, HostID: mod.node.Identity()}).Render()
	case <-time.After(2 * time.Second):
		t.Fatal("session did not end within 2s")
		return "", ""
	}
}

func TestOpShellOverALinkCarriesNetworkOriginIntoCommands(t *testing.T) {
	out, prompt := openShell(t, astral.OriginNetwork, nil, "probe\nexit\n")

	if want := prompt + "#[error_message] origin not allowed: network\nok\n" + prompt; out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestOpShellLocalRunsCommandsAsLocal(t *testing.T) {
	out, prompt := openShell(t, "", nil, "probe\nexit\n")

	if want := prompt + "#[ack] \nok\n" + prompt; out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestOpShellAsAnotherIdentityKeepsTheSessionOrigin(t *testing.T) {
	out, prompt := openShell(t, astral.OriginNetwork, astral.GenerateIdentity(), "probe\nexit\n")

	if want := prompt + "#[error_message] origin not allowed: network\nok\n" + prompt; out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

// rowsAssets hands the auth module an in-memory store and nothing else.
type rowsAssets struct{ db *gorm.DB }

func (rowsAssets) Res() resources.Resources            { return nil }
func (rowsAssets) Read(string) ([]byte, error)         { return nil, os.ErrNotExist }
func (rowsAssets) Write(string, []byte) error          { return os.ErrPermission }
func (rowsAssets) ReadData(string) ([]byte, error)     { return nil, os.ErrNotExist }
func (rowsAssets) WriteData(string, []byte) error      { return os.ErrPermission }
func (rowsAssets) LoadYAML(string, interface{}) error  { return resources.ErrNotFound }
func (rowsAssets) StoreYAML(string, interface{}) error { return os.ErrPermission }
func (a rowsAssets) Database() *gorm.DB                { return a.db }

// rowsAuth is the real auth module on mod's node holding the auth and shell rows, and mod/sys's row that lets manager
// sudo to the node on a local query.
func rowsAuth(t *testing.T, mod *Module, manager *astral.Identity) *authsrc.Module {
	t.Helper()

	db, err := gorm.Open(assets.SQLiteDialector(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := authsrc.Loader{}.Load(mod.node, rowsAssets{db: db}, log.New(nil))
	if err != nil {
		t.Fatalf("load auth: %v", err)
	}
	authority := loaded.(*authsrc.Module)

	node := mod.node.Identity()
	authority.Add(authority.Authorizers()...)
	authority.Add(mod.Authorizers()...)
	authority.Add(authmod.Func[*shell.SudoAction](func(ctx *astral.Context, a *shell.SudoAction) bool {
		return authmod.IsLocalQuery(ctx) && a.Actor().IsEqual(manager) && a.AsID.IsEqual(node)
	}))
	return authority
}

// TestOpShellAsTheNode: the manager holds sudo to the node on a local query but not shell.OpenShellAction, so it is
// refused shell.shell as the node; the node opens it as itself.
func TestOpShellAsTheNode(t *testing.T) {
	mod := probeModule(t)
	node, manager := mod.node.Identity(), astral.GenerateIdentity()
	authority := rowsAuth(t, mod, manager)
	mod.Deps.Auth = authority
	mod.Deps.Dir = resolveDir{id: node}

	shellOp, err := routing.NewOp(mod.OpShell)
	if err != nil {
		t.Fatal(err)
	}
	open := func(caller *astral.Identity, origin string) (io.ReadWriteCloser, error) {
		q := astral.Launch(query.New(caller, node, "shell.shell", map[string]string{"as": node.String()}))
		if origin != "" {
			q.Extra.Set("origin", origin)
		}
		return query.RouteInFlight(astral.NewContext(nil), shellOp, q)
	}

	for _, origin := range []string{"", astral.OriginLocal} {
		t.Run("manager/origin "+origin, func(t *testing.T) {
			ctx := authmod.WithQueryOrigin(astral.NewContext(nil), origin)
			if !authority.Authorize(ctx, &shell.SudoAction{Check: authapi.NewCheck(manager), AsID: node}) {
				t.Fatal("the manager is refused sudo to the node")
			}

			if conn, err := open(manager, origin); err == nil {
				conn.Close()
				t.Fatal("the manager opened shell.shell as the node; want refused")
			}
		})

		t.Run("node/origin "+origin, func(t *testing.T) {
			conn, err := open(node, origin)
			if err != nil {
				t.Fatalf("shell.shell as the node = %v; want accepted", err)
			}
			defer conn.Close()

			done := make(chan []byte, 1)
			go func() {
				b, _ := io.ReadAll(conn)
				done <- b
			}()
			go io.WriteString(conn, "exit\n")

			select {
			case b := <-done:
				if want := (&shell.Prompt{GuestID: node, HostID: node}).Render(); string(b) != want {
					t.Fatalf("output = %q; want the node's prompt %q", b, want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("session did not end within 2s")
			}
		})
	}
}

// note: opShellAuth admits OpenShellAction when open is set and SudoAction when
// sudo is set, and records every action it is asked about.
type opShellAuth struct {
	authmod.Module
	open, sudo bool
	actions    []authapi.Authorizable
}

func (a *opShellAuth) Authorize(_ *astral.Context, object astral.Object) bool {
	action, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	a.actions = append(a.actions, action)
	switch action.(type) {
	case *shell.OpenShellAction:
		return a.open
	case *shell.SudoAction:
		return a.sudo
	}
	return false
}

// note: opShellDir resolves every name to id, or fails with err when err is set,
// and counts the resolutions.
type opShellDir struct {
	dir.Module
	id       *astral.Identity
	err      error
	resolved int
}

func (d *opShellDir) ResolveIdentity(string) (*astral.Identity, error) {
	d.resolved++
	if d.err != nil {
		return nil, d.err
	}
	return d.id, nil
}

// note: opShellNopWriter discards the answer of a query no test reads.
type opShellNopWriter struct{}

func (opShellNopWriter) Write(p []byte) (int, error) { return len(p), nil }
func (opShellNopWriter) Close() error                { return nil }

// note: opShellCall invokes OpShell directly with args and returns the query and
// the error of OpShell, so a test can check whether OpShell resolved the query.
func opShellCall(t *testing.T, mod *Module, args opShellArgs) (*routing.IncomingQuery, error) {
	t.Helper()

	q := routing.NewIncomingQuery(query.New(astral.GenerateIdentity(), mod.node.Identity(), "shell", nil), opShellNopWriter{}, "")
	return q, mod.OpShell(astral.NewContext(nil), q, args)
}

func TestOpShellRejectsACallerDeniedTheOpenShellAction(t *testing.T) {
	mod := probeModule(t)
	authz := &opShellAuth{}
	dirmod := &opShellDir{id: astral.GenerateIdentity()}
	mod.Deps.Auth, mod.Deps.Dir = authz, dirmod
	shellOp, err := routing.NewOp(mod.OpShell)
	if err != nil {
		t.Fatal(err)
	}

	q := astral.Launch(query.New(astral.GenerateIdentity(), mod.node.Identity(), "shell", map[string]string{"as": "bob"}))
	conn, err := query.RouteInFlight(astral.NewContext(nil), shellOp, q)

	if !errors.Is(err, &astral.ErrRejected{}) {
		t.Fatalf("shell.shell = %v, %v; want ErrRejected", conn, err)
	}
	if len(authz.actions) != 1 {
		t.Fatalf("Authorize called %d times, want once for OpenShellAction", len(authz.actions))
	}
	if _, ok := authz.actions[0].(*shell.OpenShellAction); !ok {
		t.Fatalf("first action = %T, want *shell.OpenShellAction", authz.actions[0])
	}
	if dirmod.resolved != 0 {
		t.Fatalf("ResolveIdentity called %d times after the denial, want 0", dirmod.resolved)
	}
}

func TestOpShellReturnsTheResolveErrorOfAs(t *testing.T) {
	mod := probeModule(t)
	errResolve := errors.New("resolve failed")
	mod.Deps.Auth = &opShellAuth{open: true, sudo: true}
	mod.Deps.Dir = &opShellDir{err: errResolve}

	q, err := opShellCall(t, mod, opShellArgs{As: "bob"})

	if !errors.Is(err, errResolve) {
		t.Fatalf("OpShell() = %v, want %v", err, errResolve)
	}
	if q.Reject() != nil {
		t.Fatal("OpShell() resolved the query; a failed resolution must open no session")
	}
}

func TestOpShellDeniesASudoTheCallerIsNotGranted(t *testing.T) {
	mod := probeModule(t)
	asID := astral.GenerateIdentity()
	authz := &opShellAuth{open: true}
	mod.Deps.Auth = authz
	mod.Deps.Dir = &opShellDir{id: asID}

	q, err := opShellCall(t, mod, opShellArgs{As: "bob"})

	if err == nil || err.Error() != "access denied" {
		t.Fatalf("OpShell() = %v, want access denied", err)
	}
	if q.Reject() != nil {
		t.Fatal("OpShell() resolved the query; a denied sudo must open no session")
	}
	if len(authz.actions) != 2 {
		t.Fatalf("Authorize called %d times, want OpenShellAction then SudoAction", len(authz.actions))
	}
	sudo, ok := authz.actions[1].(*shell.SudoAction)
	if !ok || !sudo.AsID.IsEqual(asID) {
		t.Fatalf("second action = %#v, want a SudoAction for %v", authz.actions[1], asID)
	}
}

// note: a line longer than the terminal's 64 KiB scanner buffer fails the
// session with bufio.ErrTooLong rather than EOF.
// why: the op's LogFunc is the only observer of the error OpShell returns
// after it accepted the query.
func TestOpShellReturnsTheReadErrorOfTheSession(t *testing.T) {
	mod := probeModule(t)
	shellOp, err := routing.NewOp(mod.OpShell)
	if err != nil {
		t.Fatal(err)
	}
	reported := make(chan error, 1)
	shellOp.LogFunc = func(r *routing.Report) { reported <- r.Err }

	q := astral.Launch(query.New(astral.GenerateIdentity(), mod.node.Identity(), "shell.shell", nil))
	conn, err := query.RouteInFlight(astral.NewContext(nil), shellOp, q)
	if err != nil {
		t.Fatalf("shell.shell = %v, want accepted", err)
	}
	defer conn.Close()

	// why: the session writes its prompt before it reads, so the output is
	// drained while the script is written.
	done := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(conn)
		done <- b
	}()
	go io.WriteString(conn, strings.Repeat("x", 70000)+"\n")

	select {
	case b := <-done:
		prompt := (&shell.Prompt{GuestID: q.Caller, HostID: mod.node.Identity()}).Render()
		if !strings.HasPrefix(string(b), prompt) {
			t.Fatalf("output = %q, want the prompt %q first", b, prompt)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("session did not end within 2s")
	}
	select {
	case err := <-reported:
		if !errors.Is(err, bufio.ErrTooLong) {
			t.Fatalf("OpShell() = %v, want %v", err, bufio.ErrTooLong)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OpShell did not return within 2s")
	}
}
