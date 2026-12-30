package swarmplant

import (
	"errors"

	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
)

// args returns the arguments that name path in the VFS of a node that holds its
// swarm state: one folder per object type at the root, and in it one file per
// entry, named by the entry's ID (mod/user/src/swarmstate.Name).
func args(path string) query.Args {
	return query.Args{"name": user.SwarmStateVFS, "path": path}
}

// Plant writes the entry into the files of the swarm state of n, as a root
// caller of its VFS can, and returns the ID the file is named by. The set of n
// holds the entry once n rescans its files or restarts, and its set admits it.
//
// note: it stores no entry in the set, so nothing here checks an anchor or a
// signature.
func (n *Node) Plant(ctx *astral.Context, entry astral.Object) (*astral.ObjectID, error) {
	id, err := astral.ResolveObjectID(entry)
	if err != nil {
		return nil, err
	}
	data, err := astral.EncodeBytes(entry, astral.Canonical())
	if err != nil {
		return nil, err
	}

	ch, err := n.Client.QueryChannel(ctx, vfs.MethodWrite, args("/"+entry.ObjectType()+"/"+id.String()))
	if err != nil {
		return nil, err
	}
	defer ch.Close()

	if err = ch.Switch(channel.ExpectAck, channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx)); err != nil {
		return nil, err
	}

	// why the send beside the read: the vfs answers a stream over its byte
	// limit at once and stops reading.
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		blob := astral.Blob(data)
		if ch.Send(&blob) == nil {
			ch.Send(&objects.CommitMsg{})
		}
	}()

	var written *vfs.Entry
	err = ch.Switch(channel.Expect(&written), channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx))
	ch.Close()
	<-sent
	if err != nil {
		return nil, err
	}
	if written.ID != *id {
		return nil, errors.New("the file holds other content than the entry")
	}
	return id, nil
}

// Files returns the names of the files in the kind folders of the swarm state
// of n, which are entry IDs.
func (n *Node) Files(ctx *astral.Context) ([]string, error) {
	kinds, err := n.ls(ctx, "/")
	if err != nil {
		return nil, err
	}

	var names []string
	for _, kind := range kinds {
		if !kind.IsFolder() {
			continue
		}
		files, err := n.ls(ctx, "/"+string(kind.Name))
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			if !file.IsFolder() {
				names = append(names, string(file.Name))
			}
		}
	}
	return names, nil
}

// ls returns the entries of the folder at path in the files of the swarm state
// of n.
func (n *Node) ls(ctx *astral.Context, path string) ([]*vfs.Entry, error) {
	ch, err := n.Client.QueryChannel(ctx, vfs.MethodLs, args(path))
	if err != nil {
		return nil, err
	}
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
