package swarmplant

import (
	userclient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
)

// NotFound is the text of the answer of a node to the read of an entry that
// its set does not hold.
const NotFound = "swarm state entry not found"

// Set returns the entries the set of n holds, by entry ID, as n answers its
// swarm state ops. n answers a caller of the swarm alone.
func (n *Node) Set(ctx *astral.Context) (map[string]astral.Object, error) {
	return ReadSet(ctx, n.Client)
}

// ReadSet returns the entries the set of the node c reaches holds, by entry
// ID, as the node answers its swarm state ops to the caller of c. An entry the
// node lists and does not answer is left out.
func ReadSet(ctx *astral.Context, c *astrald.Client) (map[string]astral.Object, error) {
	client := userclient.New(nil, c)

	ids, errp := client.FollowSwarmState(ctx, false)
	var listed []*astral.ObjectID
	for id := range ids {
		listed = append(listed, id)
	}
	if *errp != nil {
		return nil, *errp
	}

	set := make(map[string]astral.Object, len(listed))
	err := client.ReadSwarmStateEntries(ctx, listed, func(entry astral.Object, _ error) {
		if entry == nil {
			return
		}
		if id, err := astral.ResolveObjectID(entry); err == nil {
			set[id.String()] = entry
		}
	})
	return set, err
}

// Held reports whether the set of n holds the entry id. An answer other than
// NotFound is an error.
func (n *Node) Held(ctx *astral.Context, id *astral.ObjectID) (held bool, err error) {
	var answered error
	err = userclient.New(nil, n.Client).ReadSwarmStateEntries(ctx, []*astral.ObjectID{id}, func(entry astral.Object, e error) {
		held, answered = entry != nil, e
	})
	switch {
	case err != nil:
		return false, err
	case answered != nil && answered.Error() != NotFound:
		return false, answered
	}
	return held, nil
}

// Each calls fn for each entry of set of type T.
func Each[T astral.Object](set map[string]astral.Object, fn func(id string, entry T)) {
	for id, obj := range set {
		if entry, ok := obj.(T); ok {
			fn(id, entry)
		}
	}
}
