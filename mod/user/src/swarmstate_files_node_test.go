package user_test

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

func TestFilesRoundTripOnRealVFS(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	files := swarmFilesOf(t, n)
	written := map[string][]byte{}
	for i := range 3 {
		data := []byte(fmt.Sprintf("entry %v", i))
		want, err := astral.Resolve(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		name := swarmstate.UserKinds().Names()[0] + "/" + want.String()
		id, err := files.Write(ctx, name, data)
		if err != nil {
			t.Fatalf("write %v: %v", want, err)
		}
		if *id != *want {
			t.Fatalf("write %v returned %v", want, id)
		}
		written[name] = data
	}

	n.Restart()
	files = swarmFilesOf(t, n)

	names, err := files.List(ctx)
	slices.Sort(names)
	if want := slices.Sorted(maps.Keys(written)); err != nil || !slices.Equal(names, want) {
		t.Fatalf("List after a restart = %v, %v; want %v", names, err, want)
	}
	for name, want := range written {
		if data, err := files.Read(ctx, name); err != nil || !bytes.Equal(data, want) {
			t.Errorf("Read %v after a restart = %q, %v; want %q", name, data, err, want)
		}
	}
}

// why: the vfs cuts off a stream over the byte limit of the node's identity,
// which byte_limit sets, and answers at once, which must reach the store as
// ErrFull and not block the write.
func TestFilesWriteOverByteLimitIsErrFullOnRealVFS(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "", "vfs": "byte_limit: 1000\n"})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	files := swarmFilesOf(t, n)

	_, err := files.Write(ctx, "big", make([]byte, 2000))
	if !errors.Is(err, swarmstate.ErrFull) || !errors.Is(err, vfs.ErrQuotaExceeded) {
		t.Errorf("Write = %v, want %v and %v", err, swarmstate.ErrFull, vfs.ErrQuotaExceeded)
	}
	if names, err := files.List(ctx); err != nil || len(names) != 0 {
		t.Errorf("List after a refused write = %v, %v; want none", names, err)
	}
}

// swarmFilesOf waits until the user module of n runs and returns the files of
// its SwarmState.
func swarmFilesOf(t *testing.T, n *nodetest.Node) swarmstate.Files {
	t.Helper()

	mod := n.Modules().Find("user").(*usersrc.Module)
	select {
	case <-mod.Ready():
	case <-time.After(nodetest.Timeout):
		t.Fatal("the user module did not run")
	}
	return mod.SwarmFilesForTest()
}
