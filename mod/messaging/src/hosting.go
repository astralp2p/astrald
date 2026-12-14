package messaging

import (
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
)

// hosts answers whether this node hosts the identity's mailbox now: the index
// names an unexpired hosting contract for it, and auth finds that this node
// issued it an active hosting contract. Every eligibility decision asks this: the
// routing of a delivery or a receipt, every mail operation and mail method, and
// whether a sender is local when its message is fetched.
//
// why the index is asked first: it narrows the question to mailboxes this node
// provisioned, so a target it never hosted costs a map lookup and never reaches
// auth.
//
// why auth is asked as well: the index is derived state and the contract is the
// authority. A row outlives a contract that no longer authorizes, so the row
// alone would serve past the authority's end.
//
// why the node identity is refused by name: an anonymous local caller arrives
// as the node identity, and the node is never a participant. The root rule
// answers only for a contract's issuer, so auth refuses it as well.
//
// note: auth walks from the mailbox through the hosting contracts it is the
// subject of, so one check does not grow with the mailboxes this node hosts.
//
// note: only contracts this node provisioned are indexed, by create_mailbox.
// A hosting contract auth indexed from elsewhere is not served.
func (mod *Module) hosts(identity *astral.Identity) bool {
	if identity.IsZero() || identity.IsEqual(mod.node.Identity()) {
		return false
	}

	entry, ok := mod.mailboxes.Get(identity.String())
	if !ok || !entry.validAt(time.Now()) {
		return false
	}

	return mod.Auth.Authorize(mod.ctx, &messaging.HostMailboxAction{
		Action: auth.NewAction(identity),
		Host:   mod.node.Identity(),
	})
}

// signHosting provisions the contract under which this node hosts the
// identity's mailbox, and answers the index entry it earns. This node issues
// it to the identity: one permit for host_mailbox_action with no delegation,
// valid for ContractDuration. The node signs as the issuer with its own key and
// as the subject with the identity's key, which it holds. The contract is
// indexed with auth and stored.
//
// why this node issues it: the root rule answers for the contract's issuer,
// so the walk from the mailbox reaches this node and never lets the mailbox
// act as the node (child 10, the mailbox contract flipped).
//
// why a contract of its own beside the hosted_app contract: relaying and
// hosting are separate authority, and neither grants the other.
//
// why Delegation 0: the mailbox hands the hosting on to nobody.
// Spec: .ai/system/topics/mailbox-hosting.md
func (mod *Module) signHosting(ctx *astral.Context, identity *astral.Identity) (mailbox, error) {
	signed := &auth.SignedContract{Contract: &auth.Contract{
		Issuer:  mod.node.Identity(),
		Subject: identity,
		Permits: []*auth.Permit{{
			Action:     astral.String8(messaging.HostMailboxAction{}.ObjectType()),
			Delegation: 0,
		}},
		ExpiresAt: astral.Time(time.Now().Add(mod.hostingDuration)),
	}}

	if err := mod.Auth.SignContract(ctx, signed); err != nil {
		return mailbox{}, err
	}

	if err := mod.Auth.IndexContract(ctx, signed); err != nil {
		return mailbox{}, err
	}

	if _, err := mod.Objects.Store(ctx, mod.Objects.WriteDefault(), signed); err != nil {
		return mailbox{}, err
	}

	contractID, err := astral.ResolveObjectID(signed)
	if err != nil {
		return mailbox{}, err
	}

	return mailbox{ContractID: contractID, ExpiresAt: signed.ExpiresAt.Time()}, nil
}
