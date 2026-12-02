package shell

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	dirmod "github.com/astralp2p/astrald/mod/dir"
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

// opProbe refuses the network origin the way node ops do (apphost.cancel,
// user.introduce) and acks every other origin.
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

func (allowAuth) Authorize(*astral.Context, auth.ActionObject) bool { return true }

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
	dirmod.Module
	id *astral.Identity
}

func (d resolveDir) ResolveIdentity(string) (*astral.Identity, error) { return d.id, nil }

// openShell routes a shell.shell query with origin to OpShell, sends script
// and returns everything the session wrote, and the session's prompt. A
// non-nil as opens the session with the as argument naming that identity.
func openShell(t *testing.T, origin string, as *astral.Identity, script string) (out string, prompt string) {
	t.Helper()

	shellOp, mod := openShellOp(t)
	return runShell(t, shellOp, mod, shellSession{origin: origin, as: as, script: script})
}

// note: openShellOp returns the shell.shell op of a probe module, so a test can
// set the op's LogFunc before the session runs.
func openShellOp(t *testing.T) (*routing.Op, *Module) {
	t.Helper()

	mod := probeModule(t)
	shellOp, err := routing.NewOp(mod.OpShell)
	if err != nil {
		t.Fatal(err)
	}
	return shellOp, mod
}

// note: shellSession names the origin, the as identity and the script of one
// session that runShell opens.
type shellSession struct {
	origin string
	as     *astral.Identity
	script string
}

// note: runShell is openShell over a given op and module.
func runShell(t *testing.T, shellOp *routing.Op, mod *Module, s shellSession) (out string, prompt string) {
	t.Helper()

	caller := astral.GenerateIdentity()
	guest := caller
	var args map[string]string
	if s.as != nil {
		mod.Deps.Dir = resolveDir{id: s.as}
		args = map[string]string{"as": s.as.String()}
		guest = s.as
	}
	q := astral.Launch(query.New(caller, mod.node.Identity(), "shell.shell", args))
	if s.origin != "" {
		q.Extra.Set("origin", s.origin)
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
	go io.WriteString(conn, s.script)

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

// note: opShellAuth admits ShellAction when shell is set and SudoAction when
// sudo is set, and records every action it is asked about.
type opShellAuth struct {
	authmod.Module
	shell, sudo bool
	actions     []auth.ActionObject
}

func (a *opShellAuth) Authorize(_ *astral.Context, action auth.ActionObject) bool {
	a.actions = append(a.actions, action)
	switch action.(type) {
	case *shell.ShellAction:
		return a.shell
	case *auth.SudoAction:
		return a.sudo
	}
	return false
}

// note: opShellDir resolves every name to id, or fails with err when err is set,
// and counts the resolutions.
type opShellDir struct {
	dirmod.Module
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

// note: opShellCall invokes OpShell directly with args and returns the query and
// the error of OpShell, so a test can check whether OpShell resolved the query.
func opShellCall(t *testing.T, mod *Module, args opShellArgs) (*routing.IncomingQuery, error) {
	t.Helper()

	q := routing.NewIncomingQuery(query.New(astral.GenerateIdentity(), mod.node.Identity(), "shell", nil), opShellNopWriter{}, "")
	return q, mod.OpShell(astral.NewContext(nil), q, args)
}

// note: opShellNopWriter discards the answer of a query no test reads.
type opShellNopWriter struct{}

func (opShellNopWriter) Write(p []byte) (int, error) { return len(p), nil }
func (opShellNopWriter) Close() error                { return nil }

func TestOpShellRejectsACallerDeniedTheShellAction(t *testing.T) {
	mod := probeModule(t)
	authz := &opShellAuth{}
	dir := &opShellDir{id: astral.GenerateIdentity()}
	mod.Deps.Auth, mod.Deps.Dir = authz, dir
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
		t.Fatalf("Authorize called %d times, want once for ShellAction", len(authz.actions))
	}
	if _, ok := authz.actions[0].(*shell.ShellAction); !ok {
		t.Fatalf("first action = %T, want *shell.ShellAction", authz.actions[0])
	}
	if dir.resolved != 0 {
		t.Fatalf("ResolveIdentity called %d times after the denial, want 0", dir.resolved)
	}
}

func TestOpShellReturnsTheResolveErrorOfAs(t *testing.T) {
	mod := probeModule(t)
	errResolve := errors.New("resolve failed")
	mod.Deps.Auth = &opShellAuth{shell: true, sudo: true}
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
	authz := &opShellAuth{shell: true}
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
		t.Fatalf("Authorize called %d times, want ShellAction then SudoAction", len(authz.actions))
	}
	sudo, ok := authz.actions[1].(*auth.SudoAction)
	if !ok || !sudo.AsID.IsEqual(asID) {
		t.Fatalf("second action = %#v, want a SudoAction for %v", authz.actions[1], asID)
	}
}

// note: a line longer than the terminal's 64 KiB scanner buffer fails the
// session with bufio.ErrTooLong rather than EOF.
// why: the op's LogFunc is the only observer of the error OpShell returns
// after it accepted the query.
func TestOpShellReturnsTheReadErrorOfTheSession(t *testing.T) {
	shellOp, mod := openShellOp(t)
	reported := make(chan error, 1)
	shellOp.LogFunc = func(r *routing.Report) { reported <- r.Err }

	out, prompt := runShell(t, shellOp, mod, shellSession{script: strings.Repeat("x", 70000) + "\n"})

	if !strings.HasPrefix(out, prompt) {
		t.Fatalf("output = %q, want the prompt %q first", out, prompt)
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
