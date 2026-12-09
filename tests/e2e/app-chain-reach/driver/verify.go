package main

import (
	"fmt"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/appchain"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// verify judges the run of drive and then the story again with fresh
// identities: the sets of the three nodes hold the chain of each run, and
// each step of the second run holds.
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

	c, err := driven.chain(w)
	if err != nil {
		return err
	}
	if err = appchain.Judge(ctx, w.roster(), c); err != nil {
		return fmt.Errorf("the run of drive: %w", err)
	}

	again, err := flow(ctx, w, provider.NewChecks("verify"))
	if err != nil {
		return fmt.Errorf("the story again: %w", err)
	}
	if c, err = again.chain(w); err != nil {
		return err
	}
	if err = appchain.Judge(ctx, w.roster(), c); err != nil {
		return fmt.Errorf("the story again: %w", err)
	}
	fmt.Println("oracle: node3 refuses an app of the Member node2 until node1 answers its request, serves it through node1 → node2 → app, and still refuses the app that asked for nothing")
	return nil
}
