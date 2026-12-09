package main

import (
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
	"github.com/astralp2p/astrald/tests/e2e/internal/swarmplant"
)

// driveTimeout bounds the whole of drive.
const driveTimeout = 60 * time.Second

// drive plants the scene into the files of node2: the user signs the
// memberships and the expulsion, and the keys of the scene sign the rest. The
// runner restarts node2 after it, and the set of node2 admits the files then.
//
// why node2: it links to node1 and to node3, so what it admits reaches both.
// why the user's token on node1: the user signs the memberships and the
// expulsion, and node1 holds its key.
func drive(path string) error {
	s, err := provider.Load(path)
	if err != nil {
		return err
	}
	host, err := swarmplant.AsNode(s, "node2")
	if err != nil {
		return err
	}
	user, err := swarmplant.AsUser(s, "node1")
	if err != nil {
		return err
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(driveTimeout)
	defer cancel()

	scene, err := swarmplant.NewScene(ctx, user.Signer())
	if err != nil {
		return fmt.Errorf("build the scene: %w", err)
	}
	planted, err := scene.Plant(ctx, host)
	if err != nil {
		return err
	}
	return printFacts(planted)
}
