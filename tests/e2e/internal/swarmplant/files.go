package swarmplant

import (
	"errors"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
)

// dir is the folder of a node's own VFS that holds its swarm state: one kind
// folder per object type, and in it one file per entry, named by the entry's
// ID (mod/user/src/swarmstate.Name).
const dir = "/swarmstate"

// Plant writes the entry into the files of the swarm state of n, as a root
// caller of its VFS can, and returns the ID the file is named by. The set of n
// holds the entry only after n restarts and its set admits it.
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

	ch, err := n.Client.QueryChannel(ctx, vfsapi.MethodWrite, query.Args{"path": dir + "/" + entry.ObjectType() + "/" + id.String()})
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
			ch.Send(&objectsapi.CommitMsg{})
		}
	}()

	var written *vfsapi.Entry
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
// of n, which are entry IDs. A node that has written no entry has no folder,
// and lists none.
func (n *Node) Files(ctx *astral.Context) ([]string, error) {
	kinds, err := n.ls(ctx, dir)
	if errors.Is(err, vfsapi.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var names []string
	for _, kind := range kinds {
		if !kind.IsFolder() {
			continue
		}
		files, err := n.ls(ctx, dir+"/"+string(kind.Name))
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

// ls returns the entries of the folder at path in the VFS of n.
func (n *Node) ls(ctx *astral.Context, path string) ([]*vfsapi.Entry, error) {
	ch, err := n.Client.QueryChannel(ctx, vfsapi.MethodLs, query.Args{"path": path})
	if err != nil {
		return nil, err
	}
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
