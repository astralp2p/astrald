package main

import (
	"fmt"
	"time"

	objectscli "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// readTimeout bounds one read of the bait.
const readTimeout = 10 * time.Second

// readAs reads id from target as the node reader, with its own token: the
// caller target sees is reader.
func readAs(ctx *astral.Context, reader provider.Node, target *astral.Identity, id *astral.ObjectID) ([]byte, error) {
	return provider.ReadAll(ctx, objectscli.New(target, reader.Admin()), id, readTimeout)
}

// verify holds the oracle's side: once node2 restarted and its set admitted
// the planted files, node1 holds the link of each root, node2 reads the bait
// through the link of the trusted root, and jp-leaf is refused it through the
// link of the plain root.
func verify(path string) error {
	s, err := provider.Load(path)
	if err != nil {
		return err
	}
	var f facts
	if err = s.Fact(factsKey, &f); err != nil {
		return err
	}
	var node1, node2, leaf provider.Node
	for name, dst := range map[string]*provider.Node{"node1": &node1, "node2": &node2, "jp-leaf": &leaf} {
		if *dst, err = s.Node(name); err != nil {
			return err
		}
	}
	target, err := node1.ID()
	if err != nil {
		return err
	}
	bait, err := astral.ParseID(f.Bait)
	if err != nil {
		return err
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(3 * time.Minute)
	defer cancel()

	for name, refused := range f.RefusedBefore {
		if !refused {
			return fmt.Errorf("before the links were planted, node1 did not refuse %v its bait", name)
		}
	}
	return judge(ctx, &f, node1, node2, leaf, target, bait)
}
