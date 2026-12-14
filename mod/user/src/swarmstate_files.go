package user

import (
	"errors"
	"fmt"
	"io"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// swarmStateDir is the folder of the node's own VFS that holds SwarmState.
const swarmStateDir = user.SwarmStateDir

// swarmFiles is swarmstate.Files over the node's own VFS: vfs.ls, vfs.stat and
// vfs.write sent to the node, as the node, and the content of a file read from
// the local repository.
//
// why: the vfs module has no Go API for files, only its ops (mod/vfs/module.go).
// note: the node is a root caller of its VFS, and so is its user, who can
// write the folder without the store.
type swarmFiles struct {
	node  astral.Node
	repos repoFinder
	// kinds names the kind folders List reads: swarmstate.Kinds.Names of the
	// kind table.
	kinds []string
}

// repoFinder is the part of the objects module swarmFiles reads content from.
type repoFinder interface {
	GetRepository(name string) objectsmod.Repository
}

var _ swarmstate.Files = swarmFiles{}

// List returns the names of the files in the kind folders of the set, as
// "<kind>/<entry ID>", for every kind in kinds. A kind folder that does not
// exist lists none.
//
// why the known kinds and not a listing of the root: vfs.ls answers each
// folder it lists with its ObjectID, which computes and stores the directory
// of a changed folder on every poll; a kind folder holds only files.
// why no other folder: an entry of a kind not in the table is not admitted,
// and a file at the root, left by the flat layout, holds no entry; the node
// resyncs its set from its peers.
func (f swarmFiles) List(ctx *astral.Context) ([]string, error) {
	var names []string
	for _, kind := range f.kinds {
		files, err := f.ls(ctx, swarmStateDir+"/"+kind)
		if errors.Is(err, vfsapi.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			if !file.IsFolder() {
				names = append(names, kind+"/"+string(file.Name))
			}
		}
	}
	return names, nil
}

// ls returns the entries of the folder at path.
func (f swarmFiles) ls(ctx *astral.Context, path string) ([]*vfsapi.Entry, error) {
	conn, err := f.route(ctx, vfsapi.MethodLs, query.Args{"path": path})
	if err != nil {
		return nil, err
	}
	ch := channel.New(conn)
	defer ch.Close()

	var entries []*vfsapi.Entry
	err = ch.Switch(
		func(e *vfsapi.Entry) { entries = append(entries, e) },
		channel.BreakOnEOS,
		channel.PassErrors,
		channel.FailOnEOF(),
		channel.WithContext(ctx),
	)
	return entries, err
}

// Read returns the content of the named file, cut after swarmstate.MaxEntrySize+1
// bytes. It reads the content vfs.stat names from the local repository, as
// vfs.read does, with the housekeeping mark.
//
// why the cut: a root caller can put a file of any size in the folder, and the
// store refuses one longer than swarmstate.MaxEntrySize without reading the rest.
// why not vfs.read: the store reads every entry at each start, a read that must
// leave the read times of the content unchanged (VFS 6, section 11), and an op
// runs on a detached context, which drops the housekeeping mark.
func (f swarmFiles) Read(ctx *astral.Context, name string) ([]byte, error) {
	id, err := f.stat(ctx, name)
	if err != nil {
		return nil, err
	}
	repo := f.repos.GetRepository(objectsapi.RepoLocal)
	if repo == nil {
		return nil, fmt.Errorf("repository %v not found", objectsapi.RepoLocal)
	}

	readCtx := objectsmod.WithHousekeeping(ctx.LimitZone(astral.ZoneDevice))
	r, err := repo.Read(readCtx, id, 0, swarmstate.MaxEntrySize+1)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	return io.ReadAll(r)
}

// stat returns the ID of the content of the named file.
func (f swarmFiles) stat(ctx *astral.Context, name string) (*astral.ObjectID, error) {
	conn, err := f.route(ctx, vfsapi.MethodStat, query.Args{"path": swarmStateDir + "/" + name})
	if err != nil {
		return nil, err
	}
	ch := channel.New(conn)
	defer ch.Close()

	var entry *vfsapi.Entry
	err = ch.Switch(channel.Expect(&entry), channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	return &entry.ID, nil
}

// Write creates the named file, and its kind folder when missing, and returns
// the ID of its content. A refusal by the limits of the VFS returns
// swarmstate.ErrFull.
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
