package main

import (
	"fmt"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/appchain"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// verify judges the run of drive and then the story again with fresh
// identities: every node holds both chains of each run, the chain of the old
// app among them, and each step of the second run holds.
func verify(path string) error {
	s, err := provider.Load(path)
	if err != nil {
		return err
	}
	w, err := loadWorld(s)
	if err != nil {
		return err
	}
	var driven result
	if err = s.Fact(factsKey, &driven); err != nil {
		return err
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(2 * flowTimeout)
	defer cancel()

	if err = judge(ctx, w, &driven); err != nil {
		return fmt.Errorf("the run of drive: %w", err)
	}
	again, err := flow(ctx, w, provider.NewChecks("verify"))
	if err != nil {
		return fmt.Errorf("the story again: %w", err)
	}
	if err = judge(ctx, w, again); err != nil {
		return fmt.Errorf("the story again: %w", err)
	}
	fmt.Println("oracle: an app that moved from node2 to node3 is refused node4's object as a new identity, and served it through node1 → node3 → app once node3 filed its request; the chain through node2 stays in every set")
	return nil
}

// judge holds both chains of a run in every set of the world.
func judge(ctx *astral.Context, w *world, r *result) error {
	old, moved, err := r.chains(w)
	if err != nil {
		return err
	}
	for _, c := range []appchain.Chain{old, moved} {
		if err = appchain.Judge(ctx, w.roster(), c); err != nil {
			return err
		}
	}
	return nil
}
