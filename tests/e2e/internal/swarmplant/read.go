package swarmplant

import (
	"io"

	userclient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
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
	refs, errp := userclient.New(nil, c).FollowSwarmState(ctx, false)
	var listed []*astral.ObjectID
	for ref := range refs {
		listed = append(listed, ref.ID)
	}
	if *errp != nil {
		return nil, *errp
	}

	set := make(map[string]astral.Object, len(listed))
	err := readEntries(ctx, c, listed, func(entry astral.Object, _ error) {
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
	err = readEntries(ctx, n.Client, []*astral.ObjectID{id}, func(entry astral.Object, e error) {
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

// readEntries reads the entries that ids name from the set of the node c
// reaches, over user.read_swarm_state_entry, in one batch: IDs, then eos. got
// runs once for each answer, in the order of ids: with the entry, or with the
// error the node answered for that ID. A stream the node ends before its eos
// returns the last error it answered, or io.ErrUnexpectedEOF.
//
// note: a copy of the raw read of the node (mod/user/src/swarm_sync.go),
// since astral-go no longer has a client for the op.
// todo: removed by child 6 stage 1 (bundle D), with the op.
func readEntries(ctx *astral.Context, c *astrald.Client, ids []*astral.ObjectID, got func(entry astral.Object, err error)) error {
	ch, err := c.QueryChannel(ctx, "user.read_swarm_state_entry", nil, channel.AllowUnparsed(true))
	if err != nil {
		return err
	}
	defer ch.Close()

	// why: the node answers an ID before it reads the next one.
	go func() {
		for _, id := range ids {
			if ch.Send(id) != nil {
				return
			}
		}
		_ = ch.Send(&astral.EOS{})
	}()

	var last error
	var sawEOS bool
	err = ch.Switch(
		func(e astral.Error) error {
			last = e
			got(nil, e)
			return nil
		},
		func(entry astral.Object) error {
			got(entry, nil)
			return nil
		},
		channel.MarkEOS(&sawEOS),
		channel.WithContext(ctx),
	)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return err
	case sawEOS:
		return nil
	case last != nil:
		return last
	}
	return io.ErrUnexpectedEOF
}

// Each calls fn for each entry of set of type T.
func Each[T astral.Object](set map[string]astral.Object, fn func(id string, entry T)) {
	for id, obj := range set {
		if entry, ok := obj.(T); ok {
			fn(id, entry)
		}
	}
}
