// Package appchain is the shared Go helper of the app-chain drivers: an app
// that asks its host for the right to read the objects of another node
// (apphost.request_contract), the read that right allows or refuses, and the
// check of the contracts the request leaves in the swarm state.
//
// A driver imports it as
// github.com/astralp2p/astrald/tests/e2e/internal/appchain.
package appchain

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	apphostcli "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/objects"
	objectscli "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// Within bounds each wait for a thing the swarm state sync brings to a node.
const Within = 60 * time.Second

// readTimeout bounds one read.
const readTimeout = 10 * time.Second

// retryEvery is the pause between two reads of a wait.
const retryEvery = time.Second

// readObject is the action every request of these tests asks for.
var readObject = objects.ReadObjectAction{}.ObjectType()

// App is an app registered on Host, with a client of its own. HostID is the
// identity of Host.
type App struct {
	ID     *astral.Identity
	Client *astrald.Client
	Host   provider.Node
	HostID *astral.Identity
}

// Register mints a fresh app named name on host through the node's own token,
// with no VFS: the scenarios read no file of an app.
func Register(ctx *astral.Context, host provider.Node, name string) (*App, error) {
	hostID, err := host.ID()
	if err != nil {
		return nil, err
	}
	noVFS := astral.Bool(false)
	tok, err := apphostcli.New(nil, host.Admin()).RegisterWith(ctx, &apphost.RegisterRequest{Name: astral.String8(name), Vfs: &noVFS})
	if err != nil {
		return nil, fmt.Errorf("register %q on %v: %w", name, hostID, err)
	}
	return &App{ID: tok.Identity, Client: provider.Connect(host.Endpoint, string(tok.Token)), Host: host, HostID: hostID}, nil
}

// Request asks the host of a, as a, for ReadObject, and has user, a client
// that holds the User's power on a Privileged node, approve the request there
// as that node. It returns the contract from the host to a that answers it,
// which names the request.
//
// why the User: a Privileged node answers the request of a Member host only
// when the User asks it to.
func (a *App) Request(ctx *astral.Context, user *astrald.Client) (*auth.SignedContract, error) {
	link, err := provider.RequestContract(ctx, a.Client, user, "node", &auth.Clause{Type: astral.String8(readObject)})
	if err != nil {
		return nil, fmt.Errorf("request_contract of %v on %v: %w", a.ID, a.HostID, err)
	}
	return link, nil
}

// StoreBait stores a text object on n, as n, and returns its ID.
func StoreBait(ctx *astral.Context, n provider.Node, text string) (*astral.ObjectID, error) {
	id, err := objectscli.New(nil, n.Admin()).Store(ctx, "local", astral.NewString8(text))
	if err != nil {
		return nil, fmt.Errorf("store the bait on %v: %w", n.Identity, err)
	}
	return id, nil
}

// Read reads the object id from target as a, through the host of a.
func (a *App) Read(ctx *astral.Context, target *astral.Identity, id *astral.ObjectID) ([]byte, error) {
	return provider.ReadAll(ctx, objectscli.New(target, a.Client), id, readTimeout)
}

// Refused reports whether err is the refusal of a query: a rejection with the
// default code, which is how a node answers a caller its authorizers refuse.
// Every other failure is a route or a timeout, which a retry may clear.
func Refused(err error) bool {
	var rejected *astral.ErrRejected
	return errors.As(err, &rejected) && rejected.Code == astral.CodeRejected
}

// AwaitKnownOn waits until apphost.hosts on n names the host of a for a. n
// then holds the hosted identity contract of a, so a query of a reaches n through
// its host and a refusal of n is its authorizers'.
func (a *App) AwaitKnownOn(ctx *astral.Context, n provider.Node) error {
	deadline := time.Now().Add(Within)
	for {
		hosts, errp := apphostcli.New(nil, n.Admin()).Hosts(ctx, a.ID.String())
		found := false
		for h := range hosts {
			found = found || h.IsEqual(a.HostID)
		}
		if *errp == nil && found {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("apphost.hosts on %v never named %v for %v within %v: %v", n.Identity, a.HostID, a.ID, Within, *errp)
		}
		time.Sleep(retryEvery)
	}
}

// AwaitRefusal reads id from target as a until target refuses it, and fails
// if a read succeeds or no refusal arrives within Within.
//
// why a retry: a read that fails with anything but a refusal says nothing of
// what target authorizes, such as a route the sync has not made yet.
func (a *App) AwaitRefusal(ctx *astral.Context, target *astral.Identity, id *astral.ObjectID) error {
	deadline := time.Now().Add(Within)
	for {
		_, err := a.Read(ctx, target, id)
		switch {
		case err == nil:
			return fmt.Errorf("%v read %v from %v; want a refusal", a.ID, id, target)
		case Refused(err):
			return nil
		case time.Now().After(deadline):
			return fmt.Errorf("%v saw no refusal of %v from %v within %v: %w", a.ID, id, target, Within, err)
		}
		time.Sleep(retryEvery)
	}
}

// AwaitRead reads id from target as a until it succeeds, and fails when the
// bytes are not the object or no read succeeds within Within.
func (a *App) AwaitRead(ctx *astral.Context, target *astral.Identity, id *astral.ObjectID) error {
	deadline := time.Now().Add(Within)
	for {
		data, err := a.Read(ctx, target, id)
		if err == nil {
			return checkObject(data, id)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%v read nothing of %v from %v within %v: %w", a.ID, id, target, Within, err)
		}
		time.Sleep(retryEvery)
	}
}

// checkObject fails when data is not the object id names.
func checkObject(data []byte, id *astral.ObjectID) error {
	if uint64(len(data)) != id.Size || sha256.Sum256(data) != id.Hash {
		return fmt.Errorf("read %d bytes that are not the object %v", len(data), id)
	}
	return nil
}

// CheckRequest has a ask its host for ReadObject while user approves the
// request (Request), records in checks whether the host answered with the
// link it should, and returns the ID of the request. It returns an error when
// the flow cannot go on, or when a step that does not hold ends a strict run.
func (a *App) CheckRequest(ctx *astral.Context, user *astrald.Client, checks *provider.Checks, step string) (*astral.ObjectID, error) {
	link, err := a.Request(ctx, user)
	problem := a.linkProblem(link, err)
	if err = checks.Check(step, problem == "", "%v", problem); err != nil {
		return nil, err
	}
	if link.IsNil() || link.RequestID == nil {
		return nil, fmt.Errorf("%v: no request to go on with: %v", step, problem)
	}
	return link.RequestID, nil
}

// linkProblem returns what is wrong with the answer to the request of a, or
// "": a contract from the host to a that names the request and carries the
// clause at delegation 0.
func (a *App) linkProblem(link *auth.SignedContract, err error) string {
	switch {
	case err != nil:
		return err.Error()
	case link.IsNil():
		return "no contract"
	case !link.Issuer.IsEqual(a.HostID) || !link.Subject.IsEqual(a.ID):
		return fmt.Sprintf("the link runs %v → %v; want %v → %v", link.Issuer, link.Subject, a.HostID, a.ID)
	case link.RequestID == nil:
		return "the link names no request"
	case len(link.Clauses) != 1 || link.Clauses[0].Delegation != 0:
		return fmt.Sprintf("the link carries %v; want one clause at delegation 0", link.Clauses)
	}
	return ""
}

// CheckRefused records in checks whether target refuses a the object id.
func (a *App) CheckRefused(ctx *astral.Context, checks *provider.Checks, step string, target *astral.Identity, id *astral.ObjectID) error {
	err := a.AwaitRefusal(ctx, target, id)
	return checks.Check(step, err == nil, "%v", err)
}

// CheckRead records in checks whether target serves a the object id.
func (a *App) CheckRead(ctx *astral.Context, checks *provider.Checks, step string, target *astral.Identity, id *astral.ObjectID) error {
	err := a.AwaitRead(ctx, target, id)
	return checks.Check(step, err == nil, "%v", err)
}
