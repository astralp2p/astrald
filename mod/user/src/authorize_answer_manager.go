package user

import (
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// managerAnswer allows the appointed manager the answer action of one kind of
// the kind table, for a query that originates on this node.
//
// why the manager: it answers the swarm's requests on the node it manages,
// joins and expulsions included, and may ask its node for the user key's
// signature (c7_reversal, operator 2026-12-14). Only the user key and a
// ManageSwarmAction holder add and remove nodes; the manager holds the answer
// actions by appointment, not by contract, so they stay on the notRequestable
// list of mod/auth.
// why local queries only: the clause answers for a query the manager sends to
// this node, and user.answer_request marks its context with the query's
// origin. A query from a link or an mcp listener is refused, and so is a
// context that names no origin (authmod.IsLocalQuery): a reactor, and every
// reader that checks the issuer of a stored entry, such as apphost's
// hostLink, never count the manager.
// why NodeLocal: an appointment is a record of this node, so the manager
// hands no answer on through a contract it signs.
// note: the clause decides who may answer. The keys an answer needs are
// checked where it is signed, so on a node without the user key the
// manager's approval of a join fails with the error of the signer.
type managerAnswer struct {
	actionType string
	mod        *Module
}

func (h managerAnswer) ActionType() string { return h.actionType }

func (h managerAnswer) Authorize(ctx *astral.Context, a auth.ActionObject) bool {
	return authmod.IsLocalQuery(ctx) && h.mod.isManager(a.Actor())
}

// managerAnswerAuthorizers returns one NodeLocal managerAnswer for the answer
// action of each answer kind of the kind table, the kinds of the
// SwarmKindProviders included, in the order of their action types.
//
// why apart from answerAuthorizers: it reads the kind table, which
// LoadDependencies builds first, and a test that sets the table after its
// walk registers it then.
func (mod *Module) managerAnswerAuthorizers() []authmod.TypedHandler {
	var types []string
	for _, kind := range mod.kinds.answers {
		t := kind.Action(nil, nil).ObjectType()
		if !slices.Contains(types, t) {
			types = append(types, t)
		}
	}
	slices.Sort(types)

	handlers := make([]authmod.TypedHandler, 0, len(types))
	for _, t := range types {
		handlers = append(handlers, authmod.NodeLocal(managerAnswer{actionType: t, mod: mod}))
	}
	return handlers
}

// AuthorizeManagerSeeSwarm allows the appointed manager to read the swarm's
// state on a claimed node. seeSwarmAuthorizers registers it NodeLocal.
//
// why: the manager lists the requests it answers with user.swarm_requests
// (c7_reversal).
// why NodeLocal: an appointment is a record of this node, so the manager
// hands no read on through a contract it signs.
func (mod *Module) AuthorizeManagerSeeSwarm(_ *astral.Context, a *user.SeeSwarmAction) bool {
	return mod.ActiveContract() != nil && mod.isManager(a.Actor())
}

// isManager reports whether id is the non-zero appointed manager of this
// node.
func (mod *Module) isManager(id *astral.Identity) bool {
	manager := mod.Sys.Manager()
	return !manager.IsZero() && id.IsEqual(manager)
}
