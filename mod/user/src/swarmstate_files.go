package user

import (
	"errors"
	"fmt"
	"io"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// errSwarmWatchLost ends a Watch that may no longer watch every folder.
var errSwarmWatchLost = errors.New("a watch on the swarm state folders is lost")

const (
	// swarmFolderGone holds the events after which a folder at its path is no
	// longer the watched one.
	swarmFolderGone = vfs.InDeleteSelf | vfs.InMoveSelf
	// swarmWatchMask is the mask of the watch on each folder of the set.
	swarmWatchMask = vfs.InCloseWrite | vfs.InMovedTo | vfs.InMovedFrom | vfs.InDelete | swarmFolderGone | vfs.InOnlyDir
)

// swarmFiles is swarmstate.Files over a folder of a VFS of the node: vfs.ls,
// vfs.stat and vfs.write sent to the node, as the node, and the content of a
// file read from the local repository. Watch reports the changes of the files.
//
// why: the vfs module has no Go API for files, only its ops (mod/vfs/module.go).
// note: the node is a root caller of its VFSes, and so is its user, who can
// write the files without the store.
type swarmFiles struct {
	node  astral.Node
	repos repoFinder
	// vfs is the name of the VFS, and dir the path of the folder in it that
	// holds the kind folders, "" for the root.
	vfs, dir string
	// kinds names the kind folders List reads and Watch watches:
	// swarmstate.Kinds.Names of the kind table.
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
// of a changed folder on every rescan; a kind folder holds only files.
// why no other folder: an entry of a kind not in the table is not admitted,
// and a file outside a kind folder holds no entry.
func (f swarmFiles) List(ctx *astral.Context) ([]string, error) {
	var names []string
	err := f.each(ctx, func(kind string, file *vfs.Entry) {
		names = append(names, kind+"/"+string(file.Name))
	})
	if err != nil {
		return nil, err
	}
	return names, nil
}

// each calls fn for each file in the kind folders. A kind folder that does not
// exist holds none.
func (f swarmFiles) each(ctx *astral.Context, fn func(kind string, file *vfs.Entry)) error {
	for _, kind := range f.kinds {
		files, err := f.ls(ctx, f.path(kind))
		if errors.Is(err, vfs.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		for _, file := range files {
			if !file.IsFolder() {
				fn(kind, file)
			}
		}
	}
	return nil
}

// ls returns the entries of the folder at path.
func (f swarmFiles) ls(ctx *astral.Context, path string) ([]*vfs.Entry, error) {
	conn, err := f.route(ctx, vfs.MethodLs, query.Args{"path": path})
	if err != nil {
		return nil, err
	}
	ch := channel.New(conn)
	defer ch.Close()

	var entries []*vfs.Entry
	err = ch.Switch(
		func(e *vfs.Entry) { entries = append(entries, e) },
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
	conn, err := f.route(ctx, vfs.MethodStat, query.Args{"path": f.path(name)})
	if err != nil {
		return nil, err
	}
	ch := channel.New(conn)
	defer ch.Close()

	var entry *vfs.Entry
	err = ch.Switch(channel.Expect(&entry), channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	return &entry.ID, nil
}

// Write creates the named file, and its kind folder when missing, and returns
// the ID of its content. A refusal by the limits of the node's identity,
// which cover all its VFSes, returns swarmstate.ErrFull.
func (f swarmFiles) Write(ctx *astral.Context, name string, data []byte) (*astral.ObjectID, error) {
	id, err := f.write(ctx, f.path(name), data)
	if errors.Is(err, vfs.ErrQuotaExceeded) || errors.Is(err, vfs.ErrNoInodesLeft) {
		return nil, fmt.Errorf("%w: %w", swarmstate.ErrFull, err)
	}
	return id, err
}

// write sends data to vfs.write and returns the ID the answered entry holds.
func (f swarmFiles) write(ctx *astral.Context, file string, data []byte) (*astral.ObjectID, error) {
	conn, err := f.route(ctx, vfs.MethodWrite, query.Args{"path": file})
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

	var entry *vfs.Entry
	err = ch.Switch(channel.Expect(&entry), channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx))
	// note: the close ends a send the vfs no longer reads.
	ch.Close()
	<-sent
	if err != nil {
		return nil, err
	}
	return &entry.ID, nil
}

// Watch creates each kind folder, watches them with vfs.watch, and calls changed
// once all are watched and after each change of a file in them. It returns when
// ctx ends, or with the reason the watch ended.
//
// why it creates the folders: add_watch refuses a folder that does not exist.
// why changed once all are watched: it covers the changes made before.
// why an overflow ends it: the dropped events may hold the removal of a
// watched folder, which no later event reports.
// note: changed must not block, or the vfs ends the query of a slow reader.
func (f swarmFiles) Watch(ctx *astral.Context, changed func()) error {
	for _, kind := range f.kinds {
		if err := f.mkdir(ctx, f.path(kind)); err != nil {
			return fmt.Errorf("create %v: %w", f.path(kind), err)
		}
	}

	conn, err := f.route(ctx, vfs.MethodWatch, query.Args{})
	if err != nil {
		return err
	}
	ch := channel.New(conn)
	defer ch.Close()

	err = ch.Switch(channel.ExpectAck, channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx))
	if err != nil {
		return err
	}
	for _, kind := range f.kinds {
		if err := ch.Send(&vfs.AddWatch{Path: astral.String16(f.path(kind)), Mask: swarmWatchMask}); err != nil {
			return err
		}
	}

	unwatched := len(f.kinds)
	return ch.Switch(
		func(*vfs.WatchDescriptor) {
			if unwatched--; unwatched == 0 {
				changed()
			}
		},
		func(e *vfs.WatchEvent) error {
			if e.Mask&(swarmFolderGone|vfs.InIgnored|vfs.InQOverflow) != 0 {
				return errSwarmWatchLost
			}
			changed()
			return nil
		},
		channel.PassErrors,
		channel.FailOnEOF(),
		channel.WithContext(ctx),
	)
}

// path returns the path in the VFS of the file or kind folder name.
func (f swarmFiles) path(name string) string {
	return f.dir + "/" + name
}

// mkdir creates the folder at path unless it exists.
func (f swarmFiles) mkdir(ctx *astral.Context, path string) error {
	conn, err := f.route(ctx, vfs.MethodMkdir, query.Args{"path": path})
	if err != nil {
		return err
	}
	ch := channel.New(conn)
	defer ch.Close()

	return ch.Switch(channel.ExpectAck, channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx))
}

// route sends a query about the VFS to this node, as the node, and returns its
// connection.
func (f swarmFiles) route(ctx *astral.Context, method string, args query.Args) (astral.Conn, error) {
	args["name"] = f.vfs
	q := query.New(f.node.Identity(), f.node.Identity(), method, args)
	return query.RouteInFlight(ctx.WithIdentity(f.node.Identity()), f.node, astral.Launch(q))
}
