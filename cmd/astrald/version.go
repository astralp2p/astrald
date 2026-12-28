package main

import (
	"fmt"

	"github.com/astralp2p/astrald/core"
)

func printVersion() int {
	fmt.Println(core.BuildVersion())

	return 0
}
