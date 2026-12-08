package user

import (
	"errors"
	"fmt"
	"io"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// swarmStateDir is the folder of the node's own VFS that holds SwarmState.
const swarmStateDir = "/swarmstate"

// swarmFiles is swarmstate.Files over the node's own VFS: vfs.ls, vfs.read and
// vfs.write sent to the node, as the node.
//
// why: the vfs module has no Go API for files, only its ops (mod/vfs/module.go).
// note: the node is a root caller of its VFS, and so is its user, who can
// write the folder without the store.
type swarmFiles struct {
	node astral.Node
}

var _ swarmstate.Files = swarmFiles{}

// List returns the names of the files in the folder. A node that has written
// no entry has no folder, and lists none.
func (f swarmFiles) List(ctx *astral.Context) ([]string, error) {
	conn, err := f.route(ctx, vfsapi.MethodLs, query.Args{"path": swarmStateDir})
	if err != nil {
		return nil, err
	}
	ch := channel.New(conn)
	defer ch.Close()

	var names []string
	err = ch.Switch(
		func(e *vfsapi.Entry) {
			// why: the set is a flat folder, so a folder inside it holds no entry.
			if !e.IsFolder() {
				names = append(names, string(e.Name))
			}
		},
		channel.BreakOnEOS,
		channel.PassErrors,
		channel.FailOnEOF(),
		channel.WithContext(ctx),
	)
	if errors.Is(err, vfsapi.ErrNotFound) {
		return nil, nil
	}
	return names, err
}

// Read returns the content of the named file, cut after swarmstate.MaxEntrySize+1
// bytes.
//
// why the cut: a root caller can put a file of any size in the folder, and the
// store refuses one longer than swarmstate.MaxEntrySize without reading the rest.
func (f swarmFiles) Read(ctx *astral.Context, name string) ([]byte, error) {
	args := query.Args{"path": swarmStateDir + "/" + name, "limit": swarmstate.MaxEntrySize + 1}
	conn, err := f.route(ctx, vfsapi.MethodRead, args)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	return io.ReadAll(conn)
}

// Write creates the named file and returns the ID of its content. A refusal by
// the limits of the VFS returns swarmstate.ErrFull.
func (f swarmFiles) Write(ctx *astral.Context, name string, data []byte) (*astral.ObjectID, error) {
	id, err := f.write(ctx, swarmStateDir+"/"+name, data)
	if errors.Is(err, vfsapi.ErrQuotaExceeded) || errors.Is(err, vfsapi.ErrNoInodesLeft) {
		return nil, fmt.Errorf("%w: %w", swarmstate.ErrFull, err)
	}
	return id, err
}

// write sends data to vfs.write and returns the ID the answered entry holds.
func (f swarmFiles) write(ctx *astral.Context, file string, data []byte) (*astral.ObjectID, error) {
	conn, err := f.route(ctx, vfsapi.MethodWrite, query.Args{"path": file})
	if err != nil {
		return nil, err
	}
	ch := channel.New(conn)
	defer ch.Close()

	err = ch.Switch(channel.ExpectAck, channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx))
	if err != nil {
		return nil, err
	}

	// why: the vfs answers a stream over its byte limit at once and stops
	// reading, so the content is sent while the answer is read; a send in the
	// same goroutine would block both sides.
	// note: a failed send means the vfs stopped reading; its answer says why.
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		blob := astral.Blob(data)
		if ch.Send(&blob) == nil {
			ch.Send(&objectsapi.CommitMsg{})
		}
	}()

	var entry *vfsapi.Entry
	err = ch.Switch(channel.Expect(&entry), channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx))
	// note: the close ends a send the vfs no longer reads.
	ch.Close()
	<-sent
	if err != nil {
		return nil, err
	}
	return &entry.ID, nil
}

// route sends a query to this node as the node and returns its connection.
func (f swarmFiles) route(ctx *astral.Context, method string, args query.Args) (astral.Conn, error) {
	q := query.New(f.node.Identity(), f.node.Identity(), method, args)
	return query.RouteInFlight(ctx.WithIdentity(f.node.Identity()), f.node, astral.Launch(q))
}
