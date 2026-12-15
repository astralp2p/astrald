package messaging

import (
	"errors"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/apphost"
	messagingmod "github.com/astralp2p/astrald/mod/messaging"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	"gorm.io/gorm"
)

// CreateMailbox mints a new participant: a fresh identity with the signed
// hosted_app and hosting contracts this node issues it, an optional alias and
// an access token, and indexes its mailbox. A zero duration takes
// Config.TokenDuration.
//
// why the index row is written last: the row is what serves the mailbox, so a
// create that fails at any earlier step leaves no served mailbox behind.
func (mod *Module) CreateMailbox(ctx *astral.Context, alias string, duration astral.Duration) (*messaging.MailboxCredential, error) {
	identity, err := mod.mintIdentity(ctx)
	if err != nil {
		return nil, err
	}

	hosting, err := mod.signHosting(ctx, identity)
	if err != nil {
		return nil, err
	}

	alias, err = mod.assignAlias(identity, alias)
	if err != nil {
		return nil, err
	}

	if duration == 0 {
		duration = astral.Duration(mod.config.TokenDuration)
	}

	token, err := mod.Apphost.CreateAccessToken(identity, duration)
	if err != nil {
		return nil, err
	}

	if err = mod.recordMailbox(identity, hosting); err != nil {
		return nil, err
	}

	mod.log.Logv(1, "created participant %v (%v)", alias, identity)

	return &messaging.MailboxCredential{
		Identity:  identity,
		Alias:     astral.String8(alias),
		Token:     token.Token,
		ExpiresAt: token.ExpiresAt,
	}, nil
}

// DeleteMailbox removes a participant: revokes every token and grant its
// identity holds, unsets its alias and withdraws its mailbox from this node,
// with the mail it owns. An identity whose mailbox the index does not name
// answers messagingmod.ErrIdentityNotFound.
func (mod *Module) DeleteMailbox(_ *astral.Context, identity *astral.Identity) error {
	if err := mod.FindIdentity(identity); err != nil {
		return err
	}

	if err := mod.deleteMailbox(identity); err != nil {
		return err
	}

	mod.log.Logv(1, "deleted participant %v", identity)

	return nil
}

// FindIdentity answers nil for a participant: an identity whose mailbox the
// hosting index names, served or not. Any other identity answers
// messagingmod.ErrIdentityNotFound.
//
// why the table and not its mirror: a withdrawal whose table delete failed has
// dropped the mirror and kept the row, and DeleteMailbox finds that row again.
//
// why not hosts: a participant whose hosting contract expired is still one,
// which messaging.mailbox answers and messaging.delete_mailbox removes.
func (mod *Module) FindIdentity(identity *astral.Identity) error {
	if identity == nil || identity.IsZero() {
		return messagingmod.ErrIdentityNotFound
	}

	_, err := mod.db.FindMailbox(identity)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return messagingmod.ErrIdentityNotFound
	}
	return err
}

// mintIdentity mints a fresh participant identity: a stored + indexed key and
// the signed hosted_app contract this node issues to it, mirroring apphost's
// register flow. The node signs as the issuer, the fresh key in memory as the
// subject. It adds the contract to SwarmState (addToSwarm).
// note: a sibling learns the contract through the swarm state; mod/apphost's
// host_relays reactor adds a contract this add missed.
func (mod *Module) mintIdentity(ctx *astral.Context) (*astral.Identity, error) {
	key := secp256k1.New()
	identity := secp256k1.Identity(secp256k1.PublicKey(key))

	contract := apphost.NewHostedAppContract(mod.node.Identity(), identity, ContractDuration)
	signed := &auth.SignedContract{Contract: contract}

	var err error
	if _, err = mod.Auth.SignIssuer(ctx, signed); err != nil {
		return nil, err
	}

	if signed.SubjectSig, err = secp256k1sig.SignASN1(key, contract.SignableHash()); err != nil {
		return nil, err
	}

	if err = mod.Auth.IndexContract(ctx, signed); err != nil {
		return nil, err
	}

	if _, err = mod.Objects.Store(ctx, mod.Objects.WriteDefault(), key); err != nil {
		return nil, err
	}

	if err = mod.Crypto.AddToIndex(key); err != nil {
		return nil, err
	}

	if _, err = mod.Objects.Store(ctx, mod.Objects.WriteDefault(), signed); err != nil {
		return nil, err
	}
	mod.addToSwarm(ctx, signed)

	return identity, nil
}

// addToSwarm adds signed, a hosted_app contract this node issued, to
// SwarmState while this node is a member of its swarm, and does nothing
// otherwise or without the user module. A refused add is logged and fails
// nothing.
//
// why: a sibling routes a delivery to the participant through this contract,
// and the contract reaches the sibling only through SwarmState (operator,
// 2026-12-14).
// why only a member: the contract rests on this node as a member, so an add
// before the claim's Membership is in the set answers NotYet; mod/apphost's
// host_relays reactor adds it once this node is a member.
// why a refusal fails nothing: the contract is indexed and stored, and
// host_relays adds a contract the view lacks at the next start.
func (mod *Module) addToSwarm(ctx *astral.Context, signed *auth.SignedContract) {
	if mod.User == nil || mod.User.Identity() == nil || !mod.User.IsSwarmMember(mod.node.Identity()) {
		return
	}
	if _, err := mod.User.SwarmAdd(ctx, signed); err != nil {
		mod.log.Error("add the hosted_app contract of %v to the swarm state: %v", signed.Subject, err)
	}
}

// assignAlias binds alias to the participant when one is given, and binds
// nothing when it is empty. Returns the alias actually set.
//
// why nothing is generated: an alias is node-global, so on a node holding many
// tenants' participants a generated name contends in a namespace none of them
// owns.
func (mod *Module) assignAlias(identity *astral.Identity, alias string) (string, error) {
	if alias == "" {
		return "", nil
	}

	if _, err := mod.Dir.ResolveIdentity(alias); err == nil {
		return "", errors.New("alias already taken")
	}

	return alias, mod.Dir.SetAlias(identity, alias)
}

// deleteMailbox revokes every access token the identity holds, unsets its
// alias and withdraws its mailbox, taking the mail it owns with it — both
// boxes, archived or not. A correspondent's own copy of the same
// message is owned by the correspondent and stays. The signed hosted_app and
// hosting contracts stay indexed until they expire; apphost.withdraw_hosted_app
// takes the hosted_app contract back on this node.
//
// why every token and not the one create_mailbox issued: a token reissued
// through apphost authenticates the same identity, and one left standing keeps
// a deleted participant speaking to the node.
func (mod *Module) deleteMailbox(identity *astral.Identity) error {
	if err := mod.Apphost.DeleteAccessTokens(identity); err != nil {
		return err
	}

	if err := mod.Dir.SetAlias(identity, ""); err != nil {
		return err
	}

	return mod.withdrawMailbox(identity)
}
