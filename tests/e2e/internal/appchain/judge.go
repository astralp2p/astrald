package appchain

import (
	"fmt"
	"strings"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// Named is a node of the session with its roster name.
type Named struct {
	Name string
	Node provider.Node
}

// NewChain returns the chain of the request requestID, as the strings of a
// fact name its parties.
func NewChain(requestID, app string, approver, host provider.Node) (c Chain, err error) {
	if c.RequestID, err = astral.ParseID(requestID); err != nil {
		return c, fmt.Errorf("request id %q: %w", requestID, err)
	}
	if c.App, err = astral.ParseIdentity(app); err != nil {
		return c, fmt.Errorf("app %q: %w", app, err)
	}
	if c.Approver, err = approver.ID(); err != nil {
		return c, err
	}
	c.Host, err = host.ID()
	return c, err
}

// Judge waits until the set of every node of nodes holds the chain c as
// Problems reads it, and reports what a node still lacks or holds beyond it
// when Within ends.
func Judge(ctx *astral.Context, nodes []Named, c Chain) error {
	deadline := time.Now().Add(Within)
	for {
		problems := problemsOf(ctx, nodes, c)
		if len(problems) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the sets do not hold the chain of %v:\n%v", c.RequestID, strings.Join(problems, "\n"))
		}
		time.Sleep(retryEvery)
	}
}

// problemsOf lists what the set of each node lacks of the chain c, or holds
// beyond it, each with the name of its node.
func problemsOf(ctx *astral.Context, nodes []Named, c Chain) (all []string) {
	for _, n := range nodes {
		set, err := ReadSet(ctx, n.Node)
		if err != nil {
			all = append(all, n.Name+": "+err.Error())
			continue
		}
		for _, p := range set.Problems(c) {
			all = append(all, n.Name+": "+p)
		}
	}
	return all
}
