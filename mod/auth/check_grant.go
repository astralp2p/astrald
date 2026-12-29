package auth

import (
	"fmt"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// CheckGrant returns nil when issuer can pass on every requested clause in a contract, and otherwise an error that
// names the first clause it cannot.
func CheckGrant(ctx *astral.Context, mod Module, issuer *astral.Identity, clauses []*auth.Clause) error {
	for _, c := range clauses {
		if err := auth.ValidateClause(c, true); err != nil {
			return err
		}
		action, ok := astral.New(string(c.Type)).(auth.Authorizable)
		if ok {
			action.SetActor(issuer)
		}
		if !ok || !mod.AuthorizeIssuer(ctx, action) {
			return fmt.Errorf("%w: %s: no approver can grant it", auth.ErrInvalidClause, c.Type)
		}
	}
	return nil
}
