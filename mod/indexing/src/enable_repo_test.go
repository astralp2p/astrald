package indexing

import (
	"bytes"
	"errors"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	modindexing "github.com/astralp2p/astral-go/api/indexing"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/objects"
)

// grantingAuth allows everything it is asked about.
type grantingAuth struct {
	authmod.Module
}

func (grantingAuth) Authorize(*astral.Context, authapi.Authorizable) bool { return true }

// unscannableRepository is a repository that exists and refuses to be scanned.
//
// why: the op reads the repository before it enables it, so GetRepository must
// answer. Failing the scan ends the sync goroutine at its first call, before it
// reaches the module's database, which this module does not have.
type unscannableRepository struct {
	objects.Repository
}

var errNoScan = errors.New("scan unavailable")

func (unscannableRepository) Scan(*astral.Context, bool) (<-chan *astral.ObjectID, error) {
	return nil, errNoScan
}

type oneRepoObjects struct {
	objects.Module
	name string
}

func (o oneRepoObjects) GetRepository(name string) objects.Repository {
	if name != o.name {
		return nil
	}
	return unscannableRepository{}
}

// TestEnableRepoEnablesAnAcceptedQuery: an accepted indexing.enable_repo puts
// the repository in the tree and acks the caller.
//
// why: nothing in mod/indexing or tests/ exercised a successful enable_repo, so
// the op that changes what the node indexes had coverage for its refusal path
// only.
func TestEnableRepoEnablesAnAcceptedQuery(t *testing.T) {
	caller := astral.GenerateIdentity()
	repos := newMemNode(nil, "")

	ctx, cancel := astral.NewContext(nil).WithTimeout(30 * time.Second)
	defer cancel()

	mod := &Module{
		Deps:  Deps{Auth: grantingAuth{}, Objects: oneRepoObjects{name: "local"}},
		repos: repos,
		ctx:   ctx,
		log:   log.New(caller),
	}

	// returned closes once the op itself has returned, so the assertions below
	// read the tree and the caller's bytes after every side effect.
	returned := make(chan struct{})
	op, err := routing.NewOp(func(ctx *astral.Context, q *routing.IncomingQuery, args opEnableRepoArgs) error {
		defer close(returned)
		return mod.OpEnableRepo(ctx, q, args)
	})
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	w := newRecordingWriter()
	q := astral.Launch(query.New(caller, caller, "indexing.enable_repo?repo=local", nil))

	if _, err = op.RouteQuery(ctx, q, w); err != nil {
		t.Fatalf("route indexing.enable_repo: %v", err)
	}

	select {
	case <-returned:
	case <-time.After(10 * time.Second):
		t.Fatal("indexing.enable_repo did not return")
	}

	subs, err := repos.Sub(ctx)
	if err != nil {
		t.Fatalf("read repos: %v", err)
	}
	if _, enabled := subs["local"]; !enabled {
		t.Fatal("repository local is not enabled after an accepted enable_repo")
	}
	if n := w.written(); n == 0 {
		t.Fatal("an accepted enable_repo wrote nothing to the caller; want an ack")
	}
}

// enableRepoRun routes queryString from caller to OpEnableRepo and returns what
// the caller received once the op has returned.
func enableRepoRun(t *testing.T, mod *Module, caller *astral.Identity, queryString string) *recordingWriter {
	t.Helper()

	returned := make(chan struct{})
	op, err := routing.NewOp(func(ctx *astral.Context, q *routing.IncomingQuery, args opEnableRepoArgs) error {
		defer close(returned)
		return mod.OpEnableRepo(ctx, q, args)
	})
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	w := newRecordingWriter()
	q := astral.Launch(query.New(caller, caller, queryString, nil))
	if _, err = op.RouteQuery(mod.ctx, q, w); err != nil {
		t.Fatalf("route %s: %v", queryString, err)
	}

	select {
	case <-returned:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not return", queryString)
	}
	return w
}

// TestEnableRepoDisablesAnEnabledRepository: disable=true stops the repository's
// sync, removes it from the tree and acks the caller.
func TestEnableRepoDisablesAnEnabledRepository(t *testing.T) {
	caller := astral.GenerateIdentity()
	repos := newMemNode(nil, "")

	ctx, cancel := astral.NewContext(nil).WithTimeout(30 * time.Second)
	defer cancel()

	mod := &Module{
		Deps:  Deps{Auth: grantingAuth{}, Objects: oneRepoObjects{name: "local"}},
		repos: repos,
		ctx:   ctx,
		log:   log.New(caller),
	}
	if _, err := repos.Create(ctx, "local"); err != nil {
		t.Fatalf("enable local in the tree: %v", err)
	}
	syncCtx, stopSync := ctx.WithCancel()
	defer stopSync()
	mod.syncing.Set("local", stopSync)

	w := enableRepoRun(t, mod, caller, "indexing.enable_repo?repo=local&disable=true")

	w.mu.Lock()
	reply, err := channel.NewReceiver(bytes.NewReader(w.buf.Bytes())).Receive()
	w.mu.Unlock()
	if err != nil {
		t.Fatalf("decode the disable reply: %v", err)
	}
	if _, ok := reply.(*astral.Ack); !ok {
		t.Fatalf("disable answered %v; want an ack", reply)
	}
	subs, err := repos.Sub(ctx)
	if err != nil {
		t.Fatalf("read repos: %v", err)
	}
	if _, enabled := subs["local"]; enabled {
		t.Fatal("repository local is still in the tree after disable")
	}
	if names := mod.enabledRepos(); len(names) != 0 {
		t.Fatalf("syncing repositories after disable: %v; want none", names)
	}
	if syncCtx.Err() == nil {
		t.Fatal("the sync of local was not cancelled")
	}
}

// TestEnableRepoAnswersAnUnknownRepository: a repository the objects module does
// not know is answered ErrRepositoryNotFound, and nothing is enabled.
func TestEnableRepoAnswersAnUnknownRepository(t *testing.T) {
	caller := astral.GenerateIdentity()
	repos := newMemNode(nil, "")

	ctx, cancel := astral.NewContext(nil).WithTimeout(30 * time.Second)
	defer cancel()

	mod := &Module{
		Deps:  Deps{Auth: grantingAuth{}, Objects: oneRepoObjects{name: "local"}},
		repos: repos,
		ctx:   ctx,
		log:   log.New(caller),
	}

	w := enableRepoRun(t, mod, caller, "indexing.enable_repo?repo=missing")

	if got := w.refusal(t); got != modindexing.ErrRepositoryNotFound.Error() {
		t.Fatalf("enable of an unknown repository answered %q; want %q", got, modindexing.ErrRepositoryNotFound)
	}
	if subs, _ := repos.Sub(ctx); len(subs) != 0 {
		t.Fatalf("repositories in the tree after a refusal: %d; want none", len(subs))
	}
	if names := mod.enabledRepos(); len(names) != 0 {
		t.Fatalf("syncing repositories after a refusal: %v; want none", names)
	}
}
