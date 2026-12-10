// Package swarmplant is how a scenario that tests SwarmState reaches a
// running node: it signs as the node or as the user, writes an entry into the
// files of a node's swarm state as a root caller of its VFS can, and reads
// what a node's set holds.
//
// why a plant: no op adds an arbitrary entry to a set. A node indexes files
// written outside Add at its next rescan (swarmsync.Poll, every PollInterval)
// and at its start, so a scenario plants entries into a node and restarts it,
// and Load re-checks them at once.
// note: nothing here is a test; a scenario's driver and oracle call it. The
// session view comes from the provider package.
package swarmplant

import (
	"fmt"

	"github.com/astralp2p/astral-go/api/crypto"
	cryptocli "github.com/astralp2p/astral-go/api/crypto/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// Node is a node of a run, reached with a token. The caller of its queries is
// the identity of the token: the node itself for its node token, the user for
// the user's token.
type Node struct {
	ID     *astral.Identity
	Client *astrald.Client
}

// AsNode returns the node name of the session, reached with its node token.
func AsNode(s *provider.Session, name string) (*Node, error) {
	n, err := s.Node(name)
	if err != nil {
		return nil, err
	}
	id, err := n.ID()
	if err != nil {
		return nil, fmt.Errorf("the identity of %v: %w", name, err)
	}
	return &Node{ID: id, Client: n.Admin()}, nil
}

// AsUser returns the user as the node name sees it, reached with the user's
// token. The node holds the user's key.
func AsUser(s *provider.Session, name string) (*Node, error) {
	n, err := s.Node(name)
	if err != nil {
		return nil, err
	}
	token, err := s.UserToken()
	if err != nil {
		return nil, err
	}
	var userID string
	if err = s.Fact("user_id", &userID); err != nil {
		return nil, err
	}
	id, err := astral.ParseIdentity(userID)
	if err != nil {
		return nil, fmt.Errorf("the identity of the user: %w", err)
	}
	return &Node{ID: id, Client: provider.Connect(n.Endpoint, token)}, nil
}

// Signer returns the signer of n: the identity of its token, signed by the key
// the node holds for it.
//
// why not for a node token: a node refuses a signature under its own key to
// the caller that is the node (crypto.AuthorizeSigner), so a node-token holder
// signs only for an identity it is not, such as the user's.
func (n *Node) Signer() Signer {
	return Signer{ID: n.ID, sign: func(ctx *astral.Context, hash []byte) (*crypto.Signature, error) {
		// why a nil key: the node signs with the key of the caller, the ID of n.
		return cryptocli.New(nil, n.Client).SignHash(ctx, hash, nil, "")
	}}
}
