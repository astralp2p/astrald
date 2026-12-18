// Command driver drives and judges chain-root-roles on node1, node2 and jp-leaf.
//
//	driver drive  <session.json>   files two requests and plants a link of each root; prints the IDs as JSON
//	driver verify <session.json>   after node2 restarts: the links reach node1 and the reads differ by the root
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
