package user

import (
	"errors"
	"strings"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/bip137sig"
	"github.com/astralp2p/astral-go/api/crypto"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

var errNoKeyDeriver = errors.New("user key derivation requires the bip137sig module")

var errKeyWithWords = errors.New("key excludes generate and passphrase")

type opBootstrapArgs struct {
	Generate   bool
	Passphrase string
	Key        *astral.Identity
	In         string
	Out        string
}

// OpBootstrap claims this unclaimed node for the user that BIP-39 words derive,
// or for Key through the signer of that key, and returns an access token for
// the user.
// Spec: .ai/system/protocols/user/ops/user.bootstrap.md
func (mod *Module) OpBootstrap(ctx *astral.Context, q *routing.IncomingQuery, args opBootstrapArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: the words and the passphrase are the user's key.
	switch q.Origin() {
	case "", astral.OriginLocal:
	default:
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}
	if mod.ActiveContract() != nil {
		return ch.Send(userapi.ErrAlreadyClaimed)
	}
	if !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &userapi.ClaimNodeAction{Check: auth.NewCheck(q.Caller())}) {
		return ch.Send(auth.ErrNotPermitted)
	}

	result, err := mod.claimFor(ctx, ch, args)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	// why: once the node is claimed, a session without a token reaches only the tokenless ops.
	token, err := mod.Apphost.CreateAccessToken(result.Identity, apphost.DefaultTokenDuration)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	result.Token = token.Token

	return ch.Send(result)
}

// claimFor claims this node in the mode args name and returns the reply
// without its token.
func (mod *Module) claimFor(ctx *astral.Context, ch *channel.Channel, args opBootstrapArgs) (*userapi.BootstrapResult, error) {
	if !args.Key.IsZero() {
		if args.Generate || args.Passphrase != "" {
			return nil, errKeyWithWords
		}
		if err := mod.bootstrapKey(ctx, args.Key); err != nil {
			return nil, err
		}
		return &userapi.BootstrapResult{Identity: args.Key}, nil
	}

	words, err := receiveWords(ch, args.Generate)
	if err != nil {
		return nil, err
	}

	userID, err := mod.bootstrap(ctx, words, args.Passphrase)
	if err != nil {
		return nil, err
	}

	result := &userapi.BootstrapResult{Identity: userID}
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

// bootstrap derives the user's key from words, signs the claim as the user and
// as the node, stores the key and the words, and claims the node.
// why the key before the claim: a claimed node without the user's key cannot answer user.answer_request.
func (mod *Module) bootstrap(ctx *astral.Context, words []string, passphrase string) (*astral.Identity, error) {
	key, err := mod.deriveUserKey(words, passphrase)
	if err != nil {
		return nil, err
	}

	userID := secp256k1api.Identity(secp256k1api.PublicKey(&key))
	signed, err := mod.signClaim(ctx, userID, func(c *auth.Contract) (*crypto.Signature, error) {
		return secp256k1mod.SignASN1(&key, c.SignableHash())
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

	err = mod.storeMnemonic(ctx, signed.Issuer, words)
	if err != nil {
		return nil, err
	}

	err = mod.claim(ctx, signed.Issuer, signed)
	if err != nil {
		return nil, err
	}

	return signed.Issuer, nil
}

// Spec: .ai/system/protocols/user/types/mod.user.mnemonic.md
func (mod *Module) storeMnemonic(ctx *astral.Context, userID *astral.Identity, words []string) error {
	objectID, err := mod.Objects.Store(ctx, mod.Objects.WriteDefault(), &userapi.Mnemonic{
		Words: astral.String16(strings.Join(words, " ")),
	})
	if err != nil {
		return err
	}

	return mod.db.SetMnemonic(userID, objectID)
}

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

// bootstrapKey claims the node for userID with a claim the signer of userID's
// key signs; the node stores no key and no words.
// note: a key this node indexes signs with no device press, so the node or the manager may claim again for that user.
func (mod *Module) bootstrapKey(ctx *astral.Context, userID *astral.Identity) error {
	signed, err := mod.signClaim(ctx, userID, func(c *auth.Contract) (*crypto.Signature, error) {
		return mod.Crypto.Sign(ctx, secp256k1api.FromIdentity(userID), c)
	})
	if err != nil {
		return err
	}
	return mod.claim(ctx, signed.Issuer, signed)
}

// signClaim builds the claim, a membership from userID to this node with the
// manager role, signs it with signUser and as the node, and validates it.
func (mod *Module) signClaim(ctx *astral.Context, userID *astral.Identity, signUser func(*auth.Contract) (*crypto.Signature, error)) (*auth.SignedContract, error) {
	until := astral.Time(time.Now().Add(usermod.DefaultContractValidity))
	contract, err := userapi.NewMembership(userID, mod.node.Identity(), nil, until, userapi.SwarmManagerRole{}.ObjectType())
	if err != nil {
		return nil, err
	}

	signed := &auth.SignedContract{Contract: contract}

	signed.IssuerSig, err = signUser(contract)
	if err != nil {
		return nil, err
	}

	_, err = mod.Auth.SignSubject(ctx, signed)
	if err != nil {
		return nil, err
	}

	return signed, mod.validateActiveContract(signed)
}
