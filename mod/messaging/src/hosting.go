package messaging

import (
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
)

// hosts answers whether this node hosts the identity's mailbox now: the index
// names an unexpired hosting contract for it, and auth holds an active one this
// node issued the identity. Every eligibility decision asks this: the
// routing of a delivery or a receipt, every mail operation and mail method, and
// whether a sender is local when its message is fetched.
//
// why the index is asked first: it narrows the question to mailboxes this node
// provisioned, so a target it never hosted costs a map lookup and never reaches
// auth.
//
// why auth as well: a row outlives the contract it names.
//
// why the node identity is refused by name: an anonymous local caller arrives
// as the node identity.
func (mod *Module) hosts(identity *astral.Identity) bool {
	if identity.IsZero() || identity.IsEqual(mod.node.Identity()) {
		return false
	}

	entry, ok := mod.mailboxes.Get(identity.String())
	if !ok || !entry.validAt(time.Now()) {
		return false
	}

	contracts, err := mod.Auth.SignedContracts().
		WithIssuer(mod.node.Identity()).
		WithSubject(identity).
		WithAction(&messaging.HostMailboxAction{}).
		Find(mod.ctx)
	return err == nil && len(contracts) > 0
}

// signHosting signs, indexes and stores the hosting contract from this node to
// the identity, and answers the index entry it earns.
//
// why not a permit in the hosted_app contract: an identity can get a mailbox
// after its mint.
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
