// Command driver drives and judges app-chain-reach on three nodes.
//
//	driver drive  <session.json>   the story once; prints its facts as JSON
//	driver verify <session.json>   the story again with fresh identities, and every node's set judged
package main

import (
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
