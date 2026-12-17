package messaging

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/routing"
)

// refusesOrigin answers whether the query came from where no messaging
// operation is served: over a link, or from an agent over MCP.
//
// why the MCP origin is refused here as well as in mod/shell: an operation that trusted its mount point would serve an agent wherever the router is mounted next.
func refusesOrigin(q *routing.IncomingQuery) bool {
	return q.Origin() == astral.OriginNetwork || q.Origin() == astral.OriginMCP
}

// holdsMailbox answers whether caller's mailbox is hosted here and caller holds its role.
//
// why hosts is asked as well as the role: the node holds the role, and an anonymous local caller arrives as the node.
func (mod *Module) holdsMailbox(ctx *astral.Context, caller *astral.Identity) bool {
	return mod.hosts(caller) && mod.Auth.Authorize(ctx, &messaging.HostedMailboxRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(caller)}})
}

// mayRead answers whether the caller is neither the zero identity nor this node.
//
// why the node is refused by name: an anonymous local caller arrives as the node identity.
func (mod *Module) mayRead(caller *astral.Identity) bool {
	return !caller.IsZero() && !caller.IsEqual(mod.node.Identity())
}

// admitsReader answers whether a delegated read serves the caller on the mailbox it names.
//
// why hosting is checked before auth is asked: asking would put a question about a mailbox this node does not serve to an external authority for nothing.
func (mod *Module) admitsReader(ctx *astral.Context, caller, mailbox *astral.Identity) bool {
	if !mod.mayRead(caller) || !mod.hosts(mailbox) {
		return false
	}

	return mod.Auth.Authorize(ctx, &messaging.ReadMailboxAction{
		Action:    auth.NewAction(caller),
		MailboxID: mailbox,
	})
}
