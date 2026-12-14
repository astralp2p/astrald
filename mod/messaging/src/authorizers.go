package messaging

import (
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// AuthorizeHostMailbox allows a HostMailboxAction once the walk, which starts
// at the mailbox, has reached Host as the issuer of the mailbox's hosting
// contract. Registered ChainIssuer, so it never answers for the mailbox itself
// and never lets the mailbox act as the node (child 10).
//
// A node hosts a mailbox only under a hosting contract it issued to the
// mailbox identity. A contract another node issued, or one the mailbox issued,
// authorizes nothing for this node.
//
// why the zero host is refused before the equality: Identity.IsEqual answers
// true when both sides are zero.
// Spec: .ai/system/protocols/messaging/types/mod.messaging.host_mailbox_action.md
func (mod *Module) AuthorizeHostMailbox(_ *astral.Context, a *messaging.HostMailboxAction) bool {
	return !a.Host.IsZero() && a.Actor().IsEqual(a.Host)
}

// addAuthorizers registers the rules this module answers for with auth.
//
// why the hosting root is ChainIssuer: its authority is a contract any node
// can verify, and the rule must answer only for the contract's issuer, never
// for the mailbox as the caller.
//
// why no rule answers mod.messaging.read_mailbox_action:
// an own read never asks the action.
// Another registered handler, or the external authority the deployment names, decides a delegated read.
//
// why no contract carries mod.messaging.read_mailbox_action:
// the astral-go doc comment on api/messaging ReadMailboxAction holds the reason.
//
// note: the refusal covers contracts carrying mod.messaging.read_mailbox_action alone.
// A mod.auth.sudo_action contract lets its subject act as its issuer, in a delegated read too.
// auth.sign_contract signs one only for a caller already entitled to both parties;
// apphost.register still grants an app the sudo permits it asks for.
func (mod *Module) addAuthorizers() {
	mod.Auth.Add(authmod.ChainIssuer(authmod.Func[*messaging.HostMailboxAction](mod.AuthorizeHostMailbox)))
}
