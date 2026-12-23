package src

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/bip137sig"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/astral"
)

// abandonMnemonic is the BIP-39 mnemonic of 16 zero bytes.
const abandonMnemonic = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"

// requireErrorMessage fails the test unless object is an *astral.ErrorMessage with text want.
func requireErrorMessage(t *testing.T, object astral.Object, want string) {
	t.Helper()

	msg, ok := object.(*astral.ErrorMessage)
	if !ok {
		t.Fatalf("reply = %T (%v); want *astral.ErrorMessage", object, object)
	}
	if msg.Error() != want {
		t.Fatalf("error message = %q; want %q", msg.Error(), want)
	}
}

// requireUnexpectedObject fails the test unless object is an *astral.ErrUnexpectedObject.
func requireUnexpectedObject(t *testing.T, object astral.Object) {
	t.Helper()

	e, ok := object.(*astral.ErrUnexpectedObject)
	if !ok {
		t.Fatalf("reply = %T (%v); want *astral.ErrUnexpectedObject", object, object)
	}
	if !strings.Contains(e.Error(), "unexpected object") {
		t.Fatalf("error = %q; want it to contain %q", e.Error(), "unexpected object")
	}
}

func TestOpDeriveKeyRepliesWithDerivedKey(t *testing.T) {
	mod := &Module{}
	seed := bip137sig.Seed(bytes.Repeat([]byte{0x2a}, bip137sig.SeedLengthBytes))

	want, err := mod.DeriveKey(seed, "m/0'")
	if err != nil {
		t.Fatalf("DeriveKey: %v", err)
	}

	rig := startOp(t, "derive_key", mod.OpDeriveKey, withArgs(map[string]string{"path": "m/0'"}))
	rig.sendOne(t, &seed)

	got, ok := rig.receiveOne(t).(*cryptoapi.PrivateKey)
	if !ok {
		t.Fatalf("reply is not a *crypto.PrivateKey")
	}
	if got.Type != want.Type || !bytes.Equal(got.Key, want.Key) {
		t.Fatalf("key = %s %x; want %s %x", got.Type, got.Key, want.Type, want.Key)
	}
}

func TestOpDeriveKeyRejectsInvalidPathElement(t *testing.T) {
	seed := bip137sig.Seed(make([]byte, bip137sig.SeedLengthBytes))

	rig := startOp(t, "derive_key", (&Module{}).OpDeriveKey, withArgs(map[string]string{"path": "m/x"}))
	rig.sendOne(t, &seed)

	requireErrorMessage(t, rig.receiveOne(t), `invalid path element "x"`)
}

func TestOpDeriveKeyRejectsNonSeedObject(t *testing.T) {
	// why: an ErrUnexpectedObject that carries a bip137sig.Entropy does not decode
	// on the client over binary or JSON, so a String16 is the foreign object here.
	rig := startOp(t, "derive_key", (&Module{}).OpDeriveKey,
		withArgs(map[string]string{"path": "m"}))
	rig.sendOne(t, astral.NewString16(abandonMnemonic))

	requireUnexpectedObject(t, rig.receiveOne(t))
}

func TestOpMnemonicRepliesWithWords(t *testing.T) {
	entropy := bip137sig.Entropy(make([]byte, 16))

	rig := startOp(t, "mnemonic", (&Module{}).OpMnemonic)
	rig.sendOne(t, &entropy)

	got, ok := rig.receiveOne(t).(*astral.String16)
	if !ok {
		t.Fatalf("reply is not a *astral.String16")
	}
	if string(*got) != abandonMnemonic {
		t.Fatalf("mnemonic = %q; want %q", string(*got), abandonMnemonic)
	}
}

func TestOpMnemonicRejectsNonEntropyObject(t *testing.T) {
	rig := startOp(t, "mnemonic", (&Module{}).OpMnemonic)
	rig.sendOne(t, astral.NewString16(abandonMnemonic))

	requireUnexpectedObject(t, rig.receiveOne(t))
}

func TestOpMnemonicRejectsShortEntropy(t *testing.T) {
	entropy := bip137sig.Entropy(make([]byte, 5))

	rig := startOp(t, "mnemonic", (&Module{}).OpMnemonic, withJSONInput())
	rig.sendOne(t, &entropy)

	requireErrorMessage(t, rig.receiveOne(t), bip137sig.ErrInvalidEntropySize.Error())
}

func TestOpNewEntropyDefaultsTo128Bits(t *testing.T) {
	rig := startOp(t, "new_entropy", (&Module{}).OpNewEntropy)

	got, ok := rig.receiveOne(t).(*bip137sig.Entropy)
	if !ok {
		t.Fatalf("reply is not a *bip137sig.Entropy")
	}
	if len(*got) != 16 {
		t.Fatalf("entropy length = %d bytes; want 16", len(*got))
	}
}

func TestOpNewEntropyHonoursRequestedBits(t *testing.T) {
	rig := startOp(t, "new_entropy", (&Module{}).OpNewEntropy, withArgs(map[string]string{"bits": "256"}))

	got, ok := rig.receiveOne(t).(*bip137sig.Entropy)
	if !ok {
		t.Fatalf("reply is not a *bip137sig.Entropy")
	}
	if len(*got) != 32 {
		t.Fatalf("entropy length = %d bytes; want 32", len(*got))
	}
}

func TestOpNewEntropyRejectsInvalidBits(t *testing.T) {
	rig := startOp(t, "new_entropy", (&Module{}).OpNewEntropy, withArgs(map[string]string{"bits": "7"}))

	requireErrorMessage(t, rig.receiveOne(t), "invalid entropy size: 7")
}

func TestOpSeedRepliesWithSeedUnderPassphrase(t *testing.T) {
	// note: BIP-39 test vector from the Trezor reference suite, passphrase "TREZOR".
	const want = "c55257c360c07c72029aebc1b53c05ed0362ada38ead3e3e9efa3708e53495531f09a6987599d18264c1e1c92f2cf141630c7a3c4ab7c81b2f001698e7463b04"

	rig := startOp(t, "seed", (&Module{}).OpSeed, withArgs(map[string]string{"passphrase": "TREZOR"}))
	rig.sendOne(t, astral.NewString16(abandonMnemonic))

	got, ok := rig.receiveOne(t).(*bip137sig.Seed)
	if !ok {
		t.Fatalf("reply is not a *bip137sig.Seed")
	}
	if hex.EncodeToString(*got) != want {
		t.Fatalf("seed = %x; want %s", []byte(*got), want)
	}
}

func TestOpSeedRejectsInvalidMnemonic(t *testing.T) {
	_, wantErr := bip137sig.MnemonicToEntropy([]string{"foo", "bar"})
	if wantErr == nil {
		t.Fatalf("MnemonicToEntropy accepted %q", "foo bar")
	}

	rig := startOp(t, "seed", (&Module{}).OpSeed)
	rig.sendOne(t, astral.NewString16("foo bar"))

	requireErrorMessage(t, rig.receiveOne(t), wantErr.Error())
}

func TestOpSeedRejectsNonString16Object(t *testing.T) {
	rig := startOp(t, "seed", (&Module{}).OpSeed)
	rig.sendOne(t, astral.NewString8(abandonMnemonic))

	requireUnexpectedObject(t, rig.receiveOne(t))
}
