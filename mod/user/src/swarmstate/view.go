package swarmstate

import "github.com/astralp2p/astral-go/astral"

// View is the read side of the set, the part of the store Admit may read.
type View interface {
	// Each calls fn for every entry in insertion order until fn returns false.
	Each(fn func(id *astral.ObjectID, obj astral.Object) bool)
	// Get returns the entry with the ID if the set holds it.
	Get(id *astral.ObjectID) (astral.Object, bool)
}
