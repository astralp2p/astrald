package user

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/bip137sig"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// errNoKeyDeriver answers user.bootstrap and user.derive_identity on a node
// without the bip137sig module.
var errNoKeyDeriver = errors.New("user key derivation requires the bip137sig module")

// errKeyWithWords answers user.bootstrap called with a key and with generate
// or a passphrase.
var errKeyWithWords = errors.New("key excludes generate and passphrase")

type opBootstrapArgs struct {
	Generate   bool
	Passphrase string
	// Key names the user in key mode: the node reads no words and signs the
	// claim as the user through the signer that holds the key.
	Key *astral.Identity
	In  string
	Out string
}

// OpBootstrap claims this unclaimed node for the user that BIP-39 words derive
// along UserKeyPath, and returns an access token for that user. The words
// arrive in the stream, or the node generates them under Generate and returns
// them in the reply. With Key, the node claims itself for that user instead,
// and a signer of the key signs the claim (bootstrapKey).
// Spec: .ai/system/protocols/user/ops/user.bootstrap.md
//
// why local origin only: the words and the passphrase are the user's key, and
// the op claims this node with it, so neither may arrive over a link;
// auth.sign_contract admits only local origin for the same reason.
// why the manager besides the node: the manager claims the node with its App
// token (operator decision, 2026-11-03).
// why: no named action guards this op; only the node itself or the manager may
// claim an unclaimed node (isNodeOrManager).
func (mod *Module) OpBootstrap(ctx *astral.Context, q *routing.IncomingQuery, args opBootstrapArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	switch q.Origin() {
	case "", astral.OriginLocal:
	default:
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}

	if mod.ActiveContract() != nil {
		return ch.Send(user.ErrAlreadyClaimed)
	}

	if !mod.isNodeOrManager(q.Caller()) {
		return ch.Send(auth.ErrNotPermitted)
	}

	result, err := mod.claimFor(ctx, ch, args)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	// why: once the node is claimed, a session without a token reaches the
	// gate's tokenless list only, so the claiming app receives its credential
	// as the user here.
	token, err := mod.Apphost.CreateAccessToken(result.Identity, apphostmod.DefaultTokenDuration)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	result.Token = token.Token

	return ch.Send(result)
}

// claimFor claims this node in the mode args name and returns the reply
// without its token: key mode with Key, else the words of the stream or
// generated ones, which the reply carries only when generated.
func (mod *Module) claimFor(ctx *astral.Context, ch *channel.Channel, args opBootstrapArgs) (*user.BootstrapResult, error) {
	if !args.Key.IsZero() {
		if args.Generate || args.Passphrase != "" {
			return nil, errKeyWithWords
		}
		if err := mod.bootstrapKey(ctx, args.Key); err != nil {
			return nil, err
		}
		return &user.BootstrapResult{Identity: args.Key}, nil
	}

	words, err := receiveWords(ch, args.Generate)
	if err != nil {
		return nil, err
	}

	userID, err := mod.bootstrap(ctx, words, args.Passphrase)
	if err != nil {
		return nil, err
	}

	result := &user.BootstrapResult{Identity: userID}
	if args.Generate {
		result.Mnemonic = astral.String16(strings.Join(words, " "))
	}
	return result, nil
}

// receiveWords reads the BIP-39 words from ch, or generates 24 words when
// generate is set.
func receiveWords(ch *channel.Channel, generate bool) ([]string, error) {
	if generate {
		entropy, err := bip137sig.NewEntropy(bip137sig.MaxEntropyBits)
		if err != nil {
			return nil, err
		}
		return bip137sig.EntropyToMnemonic(entropy)
	}

	var phrase *astral.String16
	err := ch.Switch(channel.Expect(&phrase), channel.FailOnEOF())
	if err != nil {
		return nil, err
	}

	return strings.Fields(string(*phrase)), nil
}

// bootstrap derives the user's key from words, signs the claim contracts as
// the user and as the node, stores the user's key and the words, and claims
// the node.
//
// why the words are kept: the user reads them back through user.mnemonic for a
// backup; the passphrase is never stored, and the words are no user asset, so
// they never sync to sibling nodes.
//
// why the key is stored before the claim: a repeat call with the same words
// completes a claim that failed after the store, while a claimed node without
// the user's key cannot answer user.answer_request.
func (mod *Module) bootstrap(ctx *astral.Context, words []string, passphrase string) (*astral.Identity, error) {
	key, err := mod.deriveUserKey(words, passphrase)
	if err != nil {
		return nil, err
	}

	userID := secp256k1.Identity(secp256k1.PublicKey(&key))
	signed, err := mod.signClaim(ctx, userID, func(c *auth.Contract) (*crypto.Signature, error) {
		return secp256k1sig.SignASN1(&key, c.SignableHash())
	})
	if err != nil {
		return nil, err
	}

	_, err = mod.Objects.Store(ctx, mod.Objects.WriteDefault(), &key)
	if err != nil {
		return nil, err
	}

	err = mod.Crypto.AddToIndex(&key)
	if err != nil {
		return nil, err
	}

	err = mod.storeMnemonic(ctx, userID, words)
	if err != nil {
		return nil, err
	}

	err = mod.claim(ctx, signed[0], signed[1:]...)
	if err != nil {
		return nil, err
	}

	return userID, nil
}

// storeMnemonic stores words as the Mnemonic of userID and records it.
// Spec: .ai/system/protocols/user/types/mod.user.mnemonic.md
func (mod *Module) storeMnemonic(ctx *astral.Context, userID *astral.Identity, words []string) error {
	objectID, err := mod.Objects.Store(ctx, mod.Objects.WriteDefault(), &user.Mnemonic{
		Words: astral.String16(strings.Join(words, " ")),
	})
	if err != nil {
		return err
	}

	return mod.db.SetMnemonic(userID, objectID)
}

// deriveUserKey derives the user's key from BIP-39 words along UserKeyPath.
//
// why one function: user.derive_identity previews the user that user.bootstrap
// claims the node for, so both derive through it.
func (mod *Module) deriveUserKey(words []string, passphrase string) (crypto.PrivateKey, error) {
	if mod.Bip137sig == nil {
		return crypto.PrivateKey{}, errNoKeyDeriver
	}

	seed, err := bip137sig.MnemonicToSeed(words, passphrase)
	if err != nil {
		return crypto.PrivateKey{}, err
	}

	return mod.Bip137sig.DeriveKey(seed, usermod.UserKeyPath)
}

// bootstrapKey claims the node for userID with the claim contracts that the
// signer of userID's key signs as the user. The node stores no key and no
// words.
//
// why Crypto.Sign: it reaches a key this node indexes and a key that a
// crypto.register_signer binding holds, such as a Coldcard's, alike; the
// binding waits for the device's press.
// note: a key this node indexes, such as one kept from an earlier claim, signs
// with no press, so the node itself or the manager may claim the node again for
// that user; the custody of that key is deferred (join decision 3a).
func (mod *Module) bootstrapKey(ctx *astral.Context, userID *astral.Identity) error {
	signed, err := mod.signClaim(ctx, userID, func(c *auth.Contract) (*crypto.Signature, error) {
		return mod.Crypto.Sign(ctx, secp256k1.FromIdentity(userID), c)
	})
	if err != nil {
		return err
	}
	return mod.claim(ctx, signed[0], signed[1:]...)
}

// signClaim builds the claim: a Membership, a ManageSwarmAction and a
// ManageUserDataAction contract from userID to this node, one expiry for all
// three (c9_claim). It signs each as the user with signUser and as the node,
// validates the Membership, verifies the others, and returns them Membership
// first. A failed or invalid signature returns the error, and the caller
// stores nothing; a Coldcard asks three presses.
//
// why not auth.sign_contract: its signer rule admits a caller that signs as
// itself, and the claiming caller is the node or the manager; the op signs the
// claim of this node and asks no signer rule.
func (mod *Module) signClaim(ctx *astral.Context, userID *astral.Identity, signUser func(*auth.Contract) (*crypto.Signature, error)) ([]*auth.SignedContract, error) {
	contracts, err := claimContracts(userID, mod.node.Identity())
	if err != nil {
		return nil, err
	}

	signed := make([]*auth.SignedContract, 0, len(contracts))
	for _, c := range contracts {
		sc := &auth.SignedContract{Contract: c}
		if sc.IssuerSig, err = signUser(c); err != nil {
			return nil, err
		}
		if _, err = mod.Auth.SignSubject(ctx, sc); err != nil {
			return nil, err
		}
		signed = append(signed, sc)
	}

	if err = mod.validateActiveContract(signed[0]); err != nil {
		return nil, err
	}
	for _, sc := range signed[1:] {
		if err = mod.Auth.VerifyContract(sc); err != nil {
			return nil, fmt.Errorf("verify: %w", err)
		}
	}
	return signed, nil
}

// claimContracts returns the unsigned claim of node for userID: the
// Membership, then one management contract of each user.ManagementActions,
// all expiring after usermod.DefaultContractValidity.
func claimContracts(userID, node *astral.Identity) ([]*auth.Contract, error) {
	until := astral.Time(time.Now().Add(usermod.DefaultContractValidity))
	m, err := user.NewMembershipUntil(userID, node, nil, until)
	if err != nil {
		return nil, err
	}

	contracts := []*auth.Contract{m}
	for _, action := range user.ManagementActions {
		c, err := user.NewManagementContract(userID, node, action, until)
		if err != nil {
			return nil, err
		}
		contracts = append(contracts, c)
	}
	return contracts, nil
}

// isNodeOrManager reports whether caller is this node or its manager.
// note: user.bootstrap, user.join and user.file_expel_request admit only these
// callers; a rule for one of the ops alone goes at that op's call site.
func (mod *Module) isNodeOrManager(caller *astral.Identity) bool {
	if caller.IsEqual(mod.node.Identity()) {
		return true
	}
	manager := mod.Sys.Manager()
	return !manager.IsZero() && caller.IsEqual(manager)
}
