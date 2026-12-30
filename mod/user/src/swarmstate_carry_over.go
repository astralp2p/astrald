package user

import (
	"fmt"
	"slices"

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

// carryOverSwarmFiles creates the VFS of the set and copies to it each entry
// file of oldSwarmStateDir that it lacks.
//
// why at every start: a copy that was cut off goes on, and entries an older
// version of the node added since are copied too.
// why the old files stay: the older version still finds its set.
func (mod *Module) carryOverSwarmFiles(ctx *astral.Context) error {
	if err := mod.VFS.CreateVFS(mod.node.Identity(), user.SwarmStateVFS); err != nil {
		return fmt.Errorf("create the vfs of the swarm state: %w", err)
	}

	from, to := mod.oldSwarmFiles(), mod.newSwarmFiles()
	missing, err := missingEntries(ctx, from, to)
	if err != nil {
		return err
	}
	for _, name := range missing {
		if err := mod.copySwarmFile(ctx, from, to, name); err != nil {
			return fmt.Errorf("carry over %v: %w", name, err)
		}
	}
	if len(missing) > 0 {
		mod.log.Log("carried over %v swarm state files to the vfs %v", len(missing), user.SwarmStateVFS)
	}
	return nil
}

// copySwarmFile copies the named file. A file it cannot read, or longer than any
// entry, is left out.
//
// why an unreadable file is no error: its content may be gone for good, and the
// node must start. It is tried again at the next start.
// note: the copy is not trusted; Load checks it as any other file.
func (mod *Module) copySwarmFile(ctx *astral.Context, from, to swarmFiles, name string) error {
	data, err := from.Read(ctx, name)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		mod.log.Error("read the old swarm state file %v: %v", name, err)
		return nil
	case len(data) > swarmstate.MaxEntrySize:
		return nil
	}
	_, err = to.Write(ctx, name, data)
	return err
}

// missingEntries returns the names of the entry files in from that to lacks, the
// oldest file first.
//
// why the oldest first: a follower reads the files in the order they were
// written, and the anchor of an entry was written before the entry.
func missingEntries(ctx *astral.Context, from, to swarmFiles) ([]string, error) {
	held := map[string]bool{}
	err := to.each(ctx, func(kind string, file *vfs.Entry) {
		if ref := entryRef(kind, string(file.Name), &file.ID); ref != nil {
			held[ref.Path()] = true
		}
	})
	if err != nil {
		return nil, err
	}

	var missing []entryFile
	err = from.each(ctx, func(kind string, file *vfs.Entry) {
		if ref := entryRef(kind, string(file.Name), &file.ID); ref != nil && !held[ref.Path()] {
			missing = append(missing, entryFile{ref: ref, written: file.ModTime})
		}
	})
	if err != nil {
		return nil, err
	}

	slices.SortStableFunc(missing, compareWritten)
	names := make([]string, len(missing))
	for i, e := range missing {
		names[i] = string(e.ref.Kind) + "/" + e.ref.ID.String()
	}
	return names, nil
}
