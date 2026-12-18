// Command driver runs the relay-contract-race story on four swarm nodes and
// prints its facts as one JSON line.
//
// No node pushes a hosted identity contract at apphost.register, so a
// provider's contract reaches the other nodes by sync alone. Each manager node runs a
// consumer app that follows the service with reach=swarm, then a provider app
// that advertises it. On the first available update for each remote provider,
// the consumer waits until its node holds the provider's hosted identity
// contract and calls it once, with no retry: 9 ordered pairs, each routed
// through the provider's node.
//
//	driver drive  <session.json>   joins node3 and node4, then the story; prints facts
//	driver verify <session.json>   the story again with fresh identities
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/astralp2p/astral-go/astral"
)

const (
	// service is advertised by this test's providers alone.
	service = "relay-race"
	// callBudget is the longest a first call may take once the consumer's node
	// holds the provider's contract: a relayed round trip on four linked siblings.
	callBudget = 1500 * time.Millisecond
	// converge bounds every wait for an asynchronous sync, link or update.
	converge = 30 * time.Second
)

// names is the roster, in order.
var names = []string{"node1", "node2", "node3", "node4"}

// consumerNodes are the nodes that host a consumer: the ones that hold the
// manager role, node1 as the User's key node and node3 and node4 by their
// join. node2 is a Member, which sees no offering of another node, so it hosts
// a provider alone.
var consumerNodes = []string{"node1", "node3", "node4"}

// pairCount is the number of ordered (consumer, provider) pairs: each consumer
// calls the provider on every other node.
var pairCount = len(consumerNodes) * (len(names) - 1)

// report is the facts of one run of the story.
type report struct {
	Steps     map[string]bool     `json:"steps"`
	Providers map[string]string   `json:"providers"` // node name -> provider app identity
	Consumers map[string]string   `json:"consumers"` // node name -> consumer app identity
	Pairs     []pair              `json:"pairs"`
	Served    map[string][]string `json:"served"` // node name -> the callers its provider served
}

// pair is one consumer's one call to one remote provider.
type pair struct {
	Consumer string `json:"consumer"` // node name
	Provider string `json:"provider"` // node name
	Ms       int64  `json:"ms"`
	Answered bool   `json:"answered"`
	Err      string `json:"err,omitempty"`
}

func main() {
	if len(os.Args) != 3 || (os.Args[1] != "drive" && os.Args[1] != "verify") {
		fmt.Fprintln(os.Stderr, "usage: driver drive|verify <session.json>")
		os.Exit(2)
	}
	r := &report{Steps: map[string]bool{}, Providers: map[string]string{},
		Consumers: map[string]string{}, Served: map[string][]string{}}
	err := run(os.Args[1], os.Args[2], r)
	if os.Args[1] == "drive" {
		out, _ := json.Marshal(map[string]any{"relay_contract_race": r})
		fmt.Println(string(out))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
}

func run(mode, path string, r *report) error {
	s, err := loadSession(path)
	if err != nil {
		return err
	}
	ctx := astral.NewContext(nil)

	if mode == "drive" {
		err = joinSwarm(ctx, s)
		if err := step(r, "node3_and_node4_joined", err == nil, "%v", err); err != nil {
			return err
		}
	}
	err = awaitMesh(ctx, s)
	if err := step(r, "four_nodes_linked_pairwise", err == nil, "%v", err); err != nil {
		return err
	}

	if err := story(ctx, s, r); err != nil {
		return err
	}
	// why only in verify mode: in drive mode the oracle judges the facts, so a
	// misrouted call is a verify failure, not a driver one
	if mode == "verify" {
		return judge(r)
	}
	return nil
}

// step records a named step and returns an error when it did not hold.
func step(r *report, name string, ok bool, format string, args ...any) error {
	r.Steps[name] = ok
	if !ok {
		return fmt.Errorf("%s: "+format, append([]any{name}, args...)...)
	}
	fmt.Fprintln(os.Stderr, "ok:", name)
	return nil
}

// judge returns an error unless every one of the 9 pairs was answered once
// within the budget and every provider served each remote consumer once.
func judge(r *report) error {
	want := pairCount
	if len(r.Pairs) != want {
		return fmt.Errorf("%d pairs called; want %d: %+v", len(r.Pairs), want, r.Pairs)
	}
	for _, p := range r.Pairs {
		if !p.Answered || p.Err != "" {
			return fmt.Errorf("%s -> %s was not answered: %q", p.Consumer, p.Provider, p.Err)
		}
		if time.Duration(p.Ms)*time.Millisecond >= callBudget {
			return fmt.Errorf("%s -> %s took %d ms; want under %v", p.Consumer, p.Provider, p.Ms, callBudget)
		}
	}
	for _, name := range names {
		if got, want := len(r.Served[name]), remoteConsumers(name); got != want {
			return fmt.Errorf("the provider on %s served %d calls; want %d: %v", name, got, want, r.Served[name])
		}
	}
	fmt.Fprintf(os.Stderr, "ok: %d pairs answered on the first call\n", want)
	return nil
}

// remoteConsumers returns how many consumers sit on a node other than name.
func remoteConsumers(name string) int {
	n := 0
	for _, c := range consumerNodes {
		if c != name {
			n++
		}
	}
	return n
}
