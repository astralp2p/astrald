package main

import (
	"fmt"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// drive runs the story once and prints its facts. A step that does not hold
// is a fact for the oracle to judge, so only a flow that cannot go on fails
// the driver.
func drive(path string) error {
	s, err := provider.Load(path)
	if err != nil {
		return err
	}
	w, err := loadWorld(s)
	if err != nil {
		return err
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(flowTimeout)
	defer cancel()

	res, err := flow(ctx, w, provider.NewChecks("drive"))
	provider.Emit(factsKey, res)
	if err != nil {
		return fmt.Errorf("the story ended early: %w", err)
	}
	return nil
}
