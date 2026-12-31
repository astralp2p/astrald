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
	return len(clauses) > 0 && !slices.ContainsFunc(clauses, func(c *auth.Clause) bool {
		return !IsAppAction(c) || auth.ValidateClause(c, false) != nil
	})
}
