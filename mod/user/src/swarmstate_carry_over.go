package user

import (
	"errors"
	"slices"
	"sync/atomic"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// oldSwarmStateDir is the folder of the node's default VFS that held SwarmState
// before it had a VFS of its own.
const oldSwarmStateDir = "/swarmstate"

// newSwarmFiles returns the files of the set, in the VFS user.SwarmStateVFS of
// the node.
func (mod *Module) newSwarmFiles() swarmFiles {
	return swarmFiles{node: mod.node, repos: mod.Objects, vfs: user.SwarmStateVFS, kinds: mod.kinds.swarm.Names()}
}

// oldSwarmFiles returns the files in oldSwarmStateDir.
func (mod *Module) oldSwarmFiles() swarmFiles {
	files := mod.newSwarmFiles()
	files.vfs, files.dir = vfs.DefaultName, oldSwarmStateDir
	return files
}

// openSwarmState creates the VFS of the set, and the store of the set in it.
//
// why the error is only logged: an error here stops the node, and each op of
// the node on the VFS tries to create it again.
func (mod *Module) openSwarmState() {
	if err := mod.VFS.CreateVFS(mod.node.Identity(), user.SwarmStateVFS); err != nil {
		mod.log.Error("create the vfs of the swarm state: %v", err)
	}

	files := &carriedSwarmFiles{
		swarmFiles: mod.newSwarmFiles(),
		old:        mod.oldSwarmFiles(),
		has:        func(id *astral.ObjectID) bool { return mod.swarmState.Has(id) },
	}
	mod.watchSwarmFiles = files.Watch
	mod.swarmState = mod.newSwarmState(files)
	// why: a rescan that takes an entry from an old file changes no file of the
	// set, so no event brings the rescan that writes its file.
	mod.swarmState.OnAdded(func(*astral.ObjectID, astral.Object) {
		if !files.done.Load() {
			mod.swarmChanged(mod.node.Identity())
		}
	})
}

// carriedSwarmFiles is swarmstate.Files over the files of the set and, for the
// entries the set lacks, the old files. So a load reads both, and the next
// rescan writes the file of each entry it took from an old one, as it writes
// back any entry without a file (swarmstate.Store.Rescan). The old files stay.
//
// why no copy before the load: a node without room for the copies, or with an
// old file it cannot read yet, still loads every other entry, and the rescan
// repeats what failed.
// note: an old file is not trusted; the store checks it as any other.
type carriedSwarmFiles struct {
	swarmFiles
	old swarmFiles
	// has reports whether the set holds the entry with the ID.
	has func(id *astral.ObjectID) bool
	// done is set once the VFS of the set holds every old entry file; the old
	// files are not read again until the next start.
	done atomic.Bool
}

var _ swarmstate.Files = (*carriedSwarmFiles)(nil)

// List returns the names of the files of the set, and of the old entry files
// whose entry the set lacks.
func (f *carriedSwarmFiles) List(ctx *astral.Context) ([]string, error) {
	names, err := f.swarmFiles.List(ctx)
	switch {
	case errors.Is(err, vfs.ErrNoVFSesLeft):
		// note: the VFS does not exist and cannot be created, so it holds no file.
	case err != nil:
		return nil, err
	}
	if f.done.Load() {
		return names, nil
	}

	left, err := f.leftBehind(ctx, names)
	if err != nil {
		return nil, err
	}
	f.done.Store(len(left) == 0)
	for _, ref := range left {
		if !f.has(ref.ID) {
			names = append(names, string(ref.Kind)+"/"+ref.ID.String())
		}
	}
	return names, nil
}

// leftBehind returns the refs of the old entry files that are not in names.
//
// why a file in place of a folder is no error: the user may keep other files in
// the default VFS, and one at that path holds no entry.
func (f *carriedSwarmFiles) leftBehind(ctx *astral.Context, names []string) ([]*user.SwarmStateRef, error) {
	held := make(map[string]bool, len(names))
	for _, name := range names {
		held[name] = true
	}

	var left []*user.SwarmStateRef
	for _, kind := range f.old.kinds {
		// why one kind at a time: a file in place of one kind folder must not hide
		// the entries of the others.
		old := f.old
		old.kinds = []string{kind}
		err := old.each(ctx, func(kind string, file *vfs.Entry) {
			ref := entryRef(kind, string(file.Name), &file.ID)
			if ref != nil && !held[kind+"/"+string(file.Name)] {
				left = append(left, ref)
			}
		})
		if err != nil && !errors.Is(err, vfs.ErrNotAFolder) {
			return nil, err
		}
	}
	return left, nil
}

// Read returns the content of the named file of the set, or of the old file when
// the set has none.
func (f *carriedSwarmFiles) Read(ctx *astral.Context, name string) ([]byte, error) {
	data, err := f.swarmFiles.Read(ctx, name)
	missing := []error{vfs.ErrNotFound, vfs.ErrNoVFSesLeft}
	if slices.ContainsFunc(missing, func(target error) bool { return errors.Is(err, target) }) {
		return f.old.Read(ctx, name)
	}
	return data, err
}

// entryRef returns the ref of the file name with the content id in the folder
// of kind, or nil when the name is not the ID of the content, so the file holds
// no entry.
func entryRef(kind, name string, id *astral.ObjectID) *user.SwarmStateRef {
	named, err := astral.ParseID(name)
	if err != nil || !named.IsEqual(id) {
		return nil
	}
	return &user.SwarmStateRef{ID: named, Kind: astral.String8(kind)}
}
