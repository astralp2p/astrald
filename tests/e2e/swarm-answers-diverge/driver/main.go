// Command driver drives and judges swarm-answers-diverge on three nodes.
//
//	driver drive  <session.json>   node2 registers an app, node3 declines the request; prints the facts as JSON
//	driver verify <session.json>   every node holds both answers and the contract of the request
package main

import (
	"encoding/json"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: driver drive|verify <session.json>")
		os.Exit(2)
	}
	modes := map[string]func(string) error{"drive": drive, "verify": verify}
	run, ok := modes[os.Args[1]]
	if !ok {
		fmt.Fprintf(os.Stderr, "FAIL: unknown mode %q\n", os.Args[1])
		os.Exit(2)
	}
	if err := run(os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
}

// facts is what drive hands to verify: the entry IDs of the request and of the
// Decline of node3.
type facts struct {
	RequestID string `json:"request_id"`
	DeclineID string `json:"decline_id"`
}

// factsKey is the name of the fact in the session.
const factsKey = "answers_diverge"

// printFacts prints f as the one JSON line a script writes as the facts.
func printFacts(f facts) error {
	line, err := json.Marshal(map[string]facts{factsKey: f})
	if err != nil {
		return err
	}
	fmt.Println(string(line))
	return nil
}
