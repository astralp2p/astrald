package swarmstate

import "github.com/astralp2p/astral-go/astral"

// Verdict is the answer of Admit for one entry.
type Verdict int

const (
	// Accept stores the entry.
	Accept Verdict = iota
	// NotYet stores nothing: an entry it rests on is not in the set yet.
	NotYet
	// Reject stores nothing: the entry can never enter the set.
	Reject
)

// Admit decides whether obj enters the set. It reads only obj, the set, the
// swarm's user and the signatures obj carries, so its answer can only move
// from NotYet to Accept or Reject and every node ends with the same set
// whatever order entries arrive in.
type Admit func(set View, obj astral.Object) Verdict
