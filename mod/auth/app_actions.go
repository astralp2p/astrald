package auth

import (
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// IsAppAction reports whether c names an action that an app owns: one of a type registered at runtime.
func IsAppAction(c *auth.Clause) bool {
	if c == nil {
		return false
	}
	_, runtime := astral.New(string(c.Type)).(*astral.RuntimeObject)
	return runtime
}

// AreAppActions reports whether clauses are valid, and each names an action that an app owns.
func AreAppActions(clauses []*auth.Clause) bool {
	return len(clauses) > 0 && ValidateRequested(clauses) == nil &&
		!slices.ContainsFunc(clauses, func(c *auth.Clause) bool { return !IsAppAction(c) })
}

// SplitAppActions parts clauses into those for actions that apps own and the others, each in the order of clauses.
func SplitAppActions(clauses []*auth.Clause) (owned, others []*auth.Clause) {
	for _, c := range clauses {
		if IsAppAction(c) {
			owned = append(owned, c)
		} else {
			others = append(others, c)
		}
	}
	return owned, others
}

// ValidateRequested refuses clauses that hold one no contract request may ask for: an action of any type this node
// knows may be asked for, and a role may not.
func ValidateRequested(clauses []*auth.Clause) error {
	for _, c := range clauses {
		if err := auth.ValidateClause(c, !IsAppAction(c)); err != nil {
			return err
		}
	}
	return nil
}
