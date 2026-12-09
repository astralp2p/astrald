// Command driver drives and judges swarm-admission-drop on three nodes.
//
//	driver drive  <session.json>   plants the scene into the files of node2; prints the IDs as JSON
//	driver verify <session.json>   after node2 restarts: what every node holds and what it never received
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

// factsKey is the name of the fact in the session: the IDs of the planted
// scene, as swarmplant.Planted.
const factsKey = "admission_drop"

// printFacts prints v as the one JSON line a script writes as the facts.
func printFacts(v any) error {
	line, err := json.Marshal(map[string]any{factsKey: v})
	if err != nil {
		return err
	}
	fmt.Println(string(line))
	return nil
}
