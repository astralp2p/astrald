package swarmplant

import (
	"bytes"
	"errors"
	"io"

	"github.com/astralp2p/astral-go/api/user"
	userclient "github.com/astralp2p/astral-go/api/user/client"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/lib/query"
)

// Set returns the entries the set of n holds, by entry ID, as n lists them
// and serves their files. n answers a caller of the swarm alone.
func (n *Node) Set(ctx *astral.Context) (map[string]astral.Object, error) {
	return ReadSet(ctx, n.Client)
}

// ReadSet returns the entries the set of the node c reaches holds, by entry
// ID: the names user.follow_swarm_state lists, each read from its file in the
// node's /swarmstate folder with vfs.read. A file the node lists and does not
// serve is left out.
//
// note: c must be the node's own token: vfs.read with no vfs argument reads
// the VFS of the caller, which is the node's for its node token.
func ReadSet(ctx *astral.Context, c *astrald.Client) (map[string]astral.Object, error) {
	refs, err := list(ctx, c)
	if err != nil {
		return nil, err
	}

	set := make(map[string]astral.Object, len(refs))
	for _, ref := range refs {
		data, err := readFile(ctx, c, ref.Path())
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			continue
		}
		entry, err := decode(data)
		if err != nil {
			continue
		}
		if id, err := astral.ResolveObjectID(entry); err == nil {
			set[id.String()] = entry
		}
	}
	return set, nil
}

// Held reports whether the set of n holds the entry id: whether n lists it.
//
// why the listing and not the file: a file stays in the folder after its
// entry is refused, and a member's reader is served it raw and refuses it
// again (c6_raw), so only the listing tells what the set holds.
func (n *Node) Held(ctx *astral.Context, id *astral.ObjectID) (bool, error) {
	refs, err := list(ctx, n.Client)
	if err != nil {
		return false, err
	}
	for _, ref := range refs {
		if ref.ID.IsEqual(id) {
			return true, nil
		}
	}
	return false, nil
}

// list returns the names of the entries the set of the node c reaches holds,
// as user.follow_swarm_state lists them.
func list(ctx *astral.Context, c *astrald.Client) ([]*user.SwarmStateRef, error) {
	refs, errp := userclient.New(nil, c).FollowSwarmState(ctx, false)
	var listed []*user.SwarmStateRef
	for ref := range refs {
		listed = append(listed, ref)
	}
	return listed, *errp
}

// readFile returns the content of the file at path in the VFS of the caller
// of c, read with vfs.read.
func readFile(ctx *astral.Context, c *astrald.Client, path string) ([]byte, error) {
	conn, err := c.Query(ctx, vfsapi.MethodRead, query.Args{"path": path})
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	data, err := io.ReadAll(conn)
	// note: a connection may wrap the end of the stream in a net.OpError.
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return data, err
}

// decode decodes the canonical encoding of an entry. An entry of a type with
// no blueprint here comes back as an *astral.UnparsedObject, so it keeps its
// ID.
func decode(data []byte) (astral.Object, error) {
	obj, _, err := astral.Decode(bytes.NewReader(data), astral.Canonical())
	if !errors.Is(err, astral.ErrBlueprintNotFound) {
		return obj, err
	}
	r := bytes.NewReader(data)
	typ, _, err := astral.CanonicalTypeDecoder(r)
	if err != nil {
		return nil, err
	}
	payload, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return astral.NewUnparsedObject(typ, payload), nil
}

// Each calls fn for each entry of set of type T.
func Each[T astral.Object](set map[string]astral.Object, fn func(id string, entry T)) {
	for id, obj := range set {
		if entry, ok := obj.(T); ok {
			fn(id, entry)
		}
	}
}
