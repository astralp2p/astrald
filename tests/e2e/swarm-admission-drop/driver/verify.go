package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
	"github.com/astralp2p/astrald/tests/e2e/internal/swarmplant"
)

const (
	// verifyWait is how long the sets of the nodes may take to converge.
	verifyWait = 90 * time.Second
	// settle is how long the oracle waits after the sets converged, and reads
	// them again: a contract of the depowered answer built late still counts.
	settle = 5 * time.Second
)

var names = []string{"node1", "node2", "node3"}

// verify waits until every node holds what the scenario expects, waits for
// settle, and checks again.
func verify(path string) error {
	s, err := provider.Load(path)
	if err != nil {
		return err
	}
	var planted swarmplant.Planted
	if err = s.Fact(factsKey, &planted); err != nil {
		return err
	}
	nodes := map[string]*swarmplant.Node{}
	for _, name := range names {
		if nodes[name], err = swarmplant.AsNode(s, name); err != nil {
			return err
		}
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(verifyWait + 2*settle + 30*time.Second)
	defer cancel()

	deadline := time.Now().Add(verifyWait)
	problems := problemsOf(ctx, nodes, &planted)
	for len(problems) > 0 && time.Now().Before(deadline) {
		time.Sleep(time.Second)
		problems = problemsOf(ctx, nodes, &planted)
	}
	if len(problems) == 0 {
		time.Sleep(settle)
		problems = problemsOf(ctx, nodes, &planted)
	}
	if len(problems) > 0 {
		return fmt.Errorf("%v", strings.Join(problems, "\n"))
	}
	fmt.Println("oracle: every node holds the kept entries and the contract of the member, none holds the foreign entry or a contract of the expelled one")
	return nil
}

// problemsOf returns what each node lacks or holds beyond the expectation.
func problemsOf(ctx *astral.Context, nodes map[string]*swarmplant.Node, p *swarmplant.Planted) (all []string) {
	for _, name := range names {
		for _, problem := range nodeProblems(ctx, nodes[name], p) {
			all = append(all, name+": "+problem)
		}
	}
	return append(all, fileProblems(ctx, nodes["node2"], p)...)
}

// nodeProblems returns what the set of n lacks or holds beyond the
// expectation, and whether n lists the foreign entry.
//
// why the listing: node2 never admits the foreign Decline, so its listing
// lacks it, while its file stays and is served raw to a member, whose reader
// rejects it (c6_raw).
func nodeProblems(ctx *astral.Context, n *swarmplant.Node, p *swarmplant.Planted) []string {
	set, err := n.Set(ctx)
	if err != nil {
		return []string{"read the set: " + err.Error()}
	}
	problems := p.Problems(set)

	id, err := astral.ParseID(p.Foreign)
	if err != nil {
		return append(problems, err.Error())
	}
	if held, err := n.Held(ctx, id); err != nil || held {
		problems = append(problems, fmt.Sprintf("lists the foreign entry: held %v, error %v; want it left out", held, err))
	}
	return problems
}

// fileProblems returns the planted files that node n lost: the scenario
// judges what the set admits, so every planted file must still be there.
func fileProblems(ctx *astral.Context, n *swarmplant.Node, p *swarmplant.Planted) (problems []string) {
	files, err := n.Files(ctx)
	if err != nil {
		return []string{"node2: list the files: " + err.Error()}
	}
	for _, id := range append([]string{p.Foreign}, p.Kept...) {
		if !slices.Contains(files, id) {
			problems = append(problems, "node2: the folder lacks the file "+id)
		}
	}
	return problems
}
