package shell

import (
	"io"
	"os"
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

func (allowAuth) Authorize(*astral.Context, authapi.Authorizable) bool { return true }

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
