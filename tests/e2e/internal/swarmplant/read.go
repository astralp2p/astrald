package swarmplant

import (
	"bytes"

	"github.com/astralp2p/astral-go/api/user"
	userclient "github.com/astralp2p/astral-go/api/user/client"
	vfsclient "github.com/astralp2p/astral-go/api/vfs/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
)

// Set returns the entries the set of n holds, by entry ID, as n answers its
// swarm state follow and vfs.read. The caller must be one that n lets read its
// VFS swarmstate, such as the node itself or the User.
func (n *Node) Set(ctx *astral.Context) (map[string]astral.Object, error) {
	return ReadSet(ctx, n.Client)
}

// ReadSet returns the entries the set of the node c reaches holds, by entry
// ID: the refs its follow lists, each read with vfs.read of its path as the
// caller of c. An entry the node lists and does not serve is left out, so the
// set is empty for a caller that may not read the VFS swarmstate.
func ReadSet(ctx *astral.Context, c *astrald.Client) (map[string]astral.Object, error) {
	refs, err := listSet(ctx, c)
	if err != nil {
		return nil, err
	}

	files := vfsclient.New(nil, c).WithName(user.SwarmStateVFS)
	set := make(map[string]astral.Object, len(refs))
	for _, ref := range refs {
		data, err := files.Read(ctx, c.HostID(), ref.Path(), 0, 0)
		if err != nil {
			continue
		}
		if entry, _, err := astral.Decode(bytes.NewReader(data), astral.Canonical()); err == nil {
			set[ref.ID.String()] = entry
		}
	}
	return set, nil
}

// Held reports whether the set of n holds the entry id: whether its follow
// lists id.
func (n *Node) Held(ctx *astral.Context, id *astral.ObjectID) (bool, error) {
	refs, err := listSet(ctx, n.Client)
	for _, ref := range refs {
		if ref.ID.IsEqual(id) {
			return true, err
		}
	}
	return false, err
}

// listSet returns the refs the follow of the node c reaches lists, up to its
// snapshot's end.
func listSet(ctx *astral.Context, c *astrald.Client) ([]*user.SwarmStateRef, error) {
	ch, errp := userclient.New(nil, c).FollowSwarmState(ctx, false)
	var refs []*user.SwarmStateRef
	for ref := range ch {
		refs = append(refs, ref)
	}
	return refs, *errp
}

// Each calls fn for each entry of set of type T.
func Each[T astral.Object](set map[string]astral.Object, fn func(id string, entry T)) {
	for id, obj := range set {
		if entry, ok := obj.(T); ok {
			fn(id, entry)
		}
	}
}
