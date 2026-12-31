package auth

import (
	"fmt"
	"slices"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/user"
)

// reservedTypes are the powers of the user: acting as another identity,
// expelling, adopting and introducing a node, counting as a swarm manager, and
// letting an app into an app group.
// The handlers and the contracts of a type decide it alone, and the node never
// asks an external authority about it.
//
// Spec: .ai/system/protocols/auth/README.md#authority
var reservedTypes = []string{
	shell.SudoAction{}.ObjectType(),
	user.ExpelNodeAction{}.ObjectType(),
	user.AdoptNodeAction{}.ObjectType(),
	user.IntroduceNodeAction{}.ObjectType(),
	user.SwarmManagerRole{}.ObjectType(),
	apphost.AppGroupMemberRole{}.ObjectType(),
}

func isReservedType(action string) bool {
	return slices.Contains(reservedTypes, action)
}

// refuseReservedType refuses an assignment that names a reserved type.
func refuseReservedType(a *authapi.AuthorizerAssignment) error {
	if !isReservedType(string(a.Action)) {
		return nil
	}
	return fmt.Errorf("external authorizer: %v is decided by the node alone", a.Action)
}
