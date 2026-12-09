package apphost

import (
	"fmt"

	"github.com/astralp2p/astral-go/lib/query"
)

// refuseRemovedArgs returns an error wrapping query.ErrUnknownArgument when
// queryString names one of the removed arguments.
//
// why: the argument binder skips a key no argument declares, so without this a
// caller still sending a removed argument is accepted and then waits for an
// input object it never sends.
func refuseRemovedArgs(queryString string, names ...string) error {
	_, params := query.Parse(queryString)
	for _, name := range names {
		if _, found := params[name]; found {
			return fmt.Errorf("%w: %s", query.ErrUnknownArgument, name)
		}
	}
	return nil
}
