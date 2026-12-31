package user_test

import (
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/astralp2p/astral-go/api/objects"
	userapi "github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	"github.com/astralp2p/astrald/mod/dir"
	"github.com/astralp2p/astrald/mod/user"
)

// note: these tests run two nodes of one user in the process (core/nodetest), claimed from the
// same words, so each holds the claim's Membership, which carries every power. A query from b
// to a whose caller is the user reaches a as a relay by b for the user.

// siblings runs two nodes of one user, links b to a and waits until each counts the other as a
// swarm member and the two are linked. It returns the nodes and the user identity. It calls each
// setup with the claimed nodes before either learns the membership of the other.
//
// why the link too: a node counts a member once SwarmState holds its membership, and links with
// it on a later pass of the reactor loop, so a query sent between the two finds no route.
func siblings(t *testing.T, setup ...func(a, b *nodetest.Node)) (a, b *nodetest.Node, userID *astral.Identity) {
	t.Helper()

	config := nodetest.Config{"user": "", "apphost": ""}
	a, b = nodetest.Run(t, config), nodetest.Run(t, config)
	claim := a.Bootstrap("")
	b.Bootstrap(string(claim.Mnemonic))
	for _, f := range setup {
		f(a, b)
	}
	storeA, storeB := swarmStoreOf(t, a), swarmStoreOf(t, b)
	nodetest.WaitFor(t, "the active contracts in the swarm states", func() bool {
		return storeA.Head() == 1 && storeB.Head() == 1
	})

	ctx, cancel := netContext()
	defer cancel()
	// why: nodes claimed apart learn each other's membership only through SwarmState, and a
	// peer's SeeSwarm admits a node by the membership it holds, so each is given the other's
	// active contract before the link.
	addEntry(t, ctx, storeA, activeContractOf(b))
	addEntry(t, ctx, storeB, activeContractOf(a))
	a.AddEndpoint(b)
	b.AddEndpoint(a)
	nodetest.WaitFor(t, "a and b count each other as swarm members and are linked", func() bool {
		return a.InSwarm(b.Identity()) && b.InSwarm(a.Identity()) &&
			a.IsLinked(b.Identity()) && b.IsLinked(a.Identity())
	})

	return a, b, claim.Identity
}

// usersOf returns the user module of n.
func usersOf(n *nodetest.Node) user.Module {
	return n.Modules().Find("user").(user.Module)
}

// netContext returns a context that reaches other nodes, bounded by nodetest.Timeout.
func netContext() (*astral.Context, func()) {
	return astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
}

// userOn returns a client of the user ops of target that routes from n as caller.
func userOn(n, target *nodetest.Node, caller *astral.Identity) *userClient.Client {
	return userClient.New(target.Identity(), core.NewClientAs(n.Node, caller))
}

// clientOn returns a client of the ops of target that routes from n as caller.
func clientOn(n, target *nodetest.Node, caller *astral.Identity) *astrald.Client {
	return core.NewClientAs(n.Node, caller).WithTarget(target.Identity())
}

// requireRejected fails the test unless err is the rejection of a relayed query.
func requireRejected(t *testing.T, what string, err error) {
	t.Helper()

	// why: ErrRejected.Is matches every code, and an unreachable peer reads as CodeUnavailable.
	// Only CodeRejected shows that the peer refused the relay.
	var rejected *astral.ErrRejected
	if !errors.As(err, &rejected) || rejected.Code != astral.CodeRejected {
		t.Fatalf("%v, relayed as the user: %v; want the query rejected with code %v", what, err, astral.CodeRejected)
	}
}

// TestMemberCannotRelayAsUser: a sibling relays no query whose caller is the user, whatever its powers.
// The same sibling asking as itself is answered,
// so the link and the membership hold.
func TestMemberCannotRelayAsUser(t *testing.T) {
	a, b, userID := siblings(t)
	ctx, cancel := netContext()
	defer cancel()

	if _, err := userOn(b, a, b.Identity()).Info(ctx); err != nil {
		t.Fatalf("user.info on a as b: %v; want a's answer", err)
	}

	_, err := userOn(b, a, userID).Info(ctx)
	requireRejected(t, "user.info on a", err)
}

// TestSyncAliasStillWorks: the alias pull asks the sibling's user.info as this node (#657), so
// it keeps working once no node relays as the user. b pulls the alias of a when it learns the
// membership of a.
func TestSyncAliasStillWorks(t *testing.T) {
	const alias = "relay-a"
	a, b, _ := siblings(t, func(a, _ *nodetest.Node) {
		if err := a.Modules().Find("dir").(dir.Module).SetAlias(a.Identity(), alias); err != nil {
			t.Fatalf("set a's alias: %v", err)
		}
	})

	names := b.Modules().Find("dir").(dir.Module)
	nodetest.WaitFor(t, "b pulls a's alias", func() bool {
		got, _ := names.GetAlias(a.Identity())
		return got == alias
	})
}

// storePath is a file in the VFS that holds the SwarmState of a node.
const storePath = "/entry"

// storeArgs returns the arguments that name storePath in the VFS of vfsID that holds its SwarmState.
func storeArgs(vfsID *astral.Identity) query.Args {
	return query.Args{"vfs": vfsID, "name": userapi.SwarmStateVFS, "path": storePath}
}

// TestMemberCannotWriteOrDeleteVFSOnPeerThroughRelayAsUser: the user is a VFS root caller
// (mod/vfs/src/authorize.go isRootCaller), so a sibling relaying as the user would replace or
// delete any file of a's own VFS. The relay is refused before the VFS answers, and a keeps
// the file it wrote. b asking a as itself is answered, so the link holds.
func TestMemberCannotWriteOrDeleteVFSOnPeerThroughRelayAsUser(t *testing.T) {
	a, b, userID := siblings(t)
	ctx, cancel := netContext()
	defer cancel()

	local := clientOn(a, a, a.Identity())
	if err := writeFile(ctx, local, a.Identity(), []byte("entry")); err != nil {
		t.Fatalf("vfs.write on a as a: %v", err)
	}

	if _, err := userOn(b, a, b.Identity()).Info(ctx); err != nil {
		t.Fatalf("user.info on a as b: %v; want a's answer", err)
	}

	relayed := clientOn(b, a, userID)
	requireRejected(t, "vfs.write on a", writeFile(ctx, relayed, a.Identity(), []byte("forged")))
	ch, err := relayed.QueryChannel(ctx, "vfs.remove", storeArgs(a.Identity()))
	if err == nil {
		ch.Close()
	}
	requireRejected(t, "vfs.remove on a", err)

	if got := readFile(t, ctx, local, a.Identity()); got != "entry" {
		t.Fatalf("a's %v reads %q; want %q", storePath, got, "entry")
	}
}

// writeFile writes content to storePath of the VFS of vfsID through c, and answers the
// rejection of the query, the refusal of the op, or nil once the file is committed.
func writeFile(ctx *astral.Context, c *astrald.Client, vfsID *astral.Identity, content []byte) error {
	return writeNamed(ctx, c, vfsID, userapi.SwarmStateVFS, content)
}

// writeNamed is writeFile for the VFS name of vfsID.
func writeNamed(ctx *astral.Context, c *astrald.Client, vfsID *astral.Identity, name string, content []byte) error {
	ch, err := c.QueryChannel(ctx, "vfs.write", query.Args{"vfs": vfsID, "name": name, "path": storePath})
	if err != nil {
		return err
	}
	defer ch.Close()

	if answer, err := ch.Receive(); err != nil {
		return err
	} else if _, ok := answer.(*astral.Ack); !ok {
		return fmt.Errorf("vfs.write answered %v", answer)
	}
	blob := astral.Blob(content)
	if err = ch.Send(&blob); err != nil {
		return err
	}
	if err = ch.Send(&objects.CommitMsg{}); err != nil {
		return err
	}
	if answer, err := ch.Receive(); err != nil {
		return err
	} else if _, ok := answer.(*vfs.Entry); !ok {
		return fmt.Errorf("vfs.write answered %v", answer)
	}
	return nil
}

// readFile returns the content of storePath of the VFS of vfsID, read through c.
func readFile(t *testing.T, ctx *astral.Context, c *astrald.Client, vfsID *astral.Identity) string {
	t.Helper()

	conn, err := c.Query(ctx, "vfs.read", storeArgs(vfsID))
	if err != nil {
		t.Fatalf("vfs.read: %v", err)
	}
	defer conn.Close()

	content, err := io.ReadAll(conn)
	// note: the in-memory connection wraps the end of the stream in a net.OpError.
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("read the file: %v", err)
	}
	return string(content)
}
