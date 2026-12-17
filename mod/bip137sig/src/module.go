package src

import (
	bip137sigapi "github.com/astralp2p/astral-go/api/bip137sig"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/core/assets"
	bip137sigmod "github.com/astralp2p/astrald/mod/bip137sig"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/btcsuite/btcd/btcutil/hdkeychain"
	"github.com/btcsuite/btcd/chaincfg"
)

type Deps struct {
	Crypto cryptomod.Module
}

type Module struct {
	Deps
	node   astral.Node
	log    *log.Logger
	assets assets.Assets
	router routing.OpRouter
}

var _ bip137sigmod.Module = &Module{}

func (mod *Module) Run(ctx *astral.Context) error {
	<-ctx.Done()
	return nil
}

func (mod *Module) Router() astral.Router {
	return &mod.router
}

func (mod *Module) CryptoEngine() cryptomod.Engine {
	return &Engine{mod: mod}
}

func (mod *Module) String() string {
	return bip137sigmod.ModuleName
}

// DeriveKey derives a secp256k1 private key from seed along the BIP-32 path on mainnet.
func (mod *Module) DeriveKey(seed bip137sigapi.Seed, path string) (privateKey cryptoapi.PrivateKey, err error) {
	derivationPath, err := bip137sigapi.ParseDerivationPath(path)
	if err != nil {
		return privateKey, err
	}

	key, err := hdkeychain.NewMaster(seed, &chaincfg.MainNetParams)
	if err != nil {
		return privateKey, err
	}

	for _, idx := range derivationPath {
		key, err = key.Derive(idx)
		if err != nil {
			return privateKey, err
		}
	}

	ecpPrivateKey, err := key.ECPrivKey()
	if err != nil {
		return
	}

	return cryptoapi.PrivateKey{
		Type: secp256k1.KeyType,
		Key:  ecpPrivateKey.Serialize(),
	}, nil
}

// GenerateSeed builds a seed from fresh default-strength entropy with an empty passphrase.
func (mod *Module) GenerateSeed() (seed bip137sigapi.Seed, err error) {
	entropy, err := bip137sigapi.NewEntropy(bip137sigapi.DefaultEntropyBits)
	if err != nil {
		return seed, err
	}

	words, err := bip137sigapi.EntropyToMnemonic(entropy)
	if err != nil {
		return seed, err
	}

	return bip137sigapi.MnemonicToSeed(words, "")
}
