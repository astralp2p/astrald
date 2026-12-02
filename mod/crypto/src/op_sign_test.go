package crypto

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
)

// note: opSignHash is the hash the hash-signing cases sign.
var opSignHash = bytes.Repeat([]byte{9}, 32)

// note: opSignModule returns a Module running as node, with an auth table that grants
// no sudo until a test adds a pair, and no engine until a test adds one.
func opSignModule(node *astral.Identity) *Module {
	return &Module{
		node: &identityNode{id: node},
		Deps: Deps{Auth: &sudoTable{pairs: map[[2]string]bool{}}},
	}
}

// note: opSignKeyArg renders the public key of id as the ops' key argument.
func opSignKeyArg(t *testing.T, id *astral.Identity) string {
	t.Helper()

	text, err := secp256k1.FromIdentity(id).MarshalText()
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	return string(text)
}

// note: opSignSend writes one object into the op, failing the test when the op stops
// reading.
func (rig *opRig) opSignSend(t *testing.T, object astral.Object) {
	t.Helper()

	done := make(chan error, 1)
	go func() { done <- rig.send.Send(object) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("send %s: %v", object.ObjectType(), err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not read %s", rig.name, object.ObjectType())
	}
}

// note: opSignExpectError reads one answer and fails the test unless it is an
// error_message reading want.
func (rig *opRig) opSignExpectError(t *testing.T, want string) {
	t.Helper()

	answer, ok := rig.receiveOne(t).(*astral.ErrorMessage)
	if !ok {
		t.Fatalf("answer is not an error_message; want %q", want)
	}
	if answer.Error() != want {
		t.Fatalf("error_message is %q; want %q", answer.Error(), want)
	}
}

// note: opSignExpectLocal reads one answer and fails the test unless it is the
// signature localEngine produces.
func (rig *opRig) opSignExpectLocal(t *testing.T) {
	t.Helper()

	answer, ok := rig.receiveOne(t).(*crypto.Signature)
	if !ok {
		t.Fatalf("answer is not a signature")
	}
	if string(answer.Data) != "local" {
		t.Fatalf("signature data is %q; want the local engine's", answer.Data)
	}
}

// note: opSignExpectAck reads one answer and fails the test unless it is an ack.
func (rig *opRig) opSignExpectAck(t *testing.T) {
	t.Helper()

	if answer := rig.receiveOne(t); answer.ObjectType() != (&astral.Ack{}).ObjectType() {
		t.Fatalf("answer is %v; want ack", answer.ObjectType())
	}
}

// note: opSignExpectEnd sends EOS, expects EOS back and a nil outcome from the op.
func (rig *opRig) opSignExpectEnd(t *testing.T) {
	t.Helper()

	rig.opSignSend(t, &astral.EOS{})
	if answer := rig.receiveOne(t); answer.ObjectType() != (&astral.EOS{}).ObjectType() {
		t.Fatalf("answer to EOS is %v; want eos", answer.ObjectType())
	}
	rig.opSignExpectNilOutcome(t)
}

// note: opSignExpectNilOutcome fails the test unless the op returned nil.
func (rig *opRig) opSignExpectNilOutcome(t *testing.T) {
	t.Helper()

	if err := rig.opError(); err != nil {
		t.Fatalf("op returned %v; want nil", err)
	}
}

// note: opSignFailingText stands in for a text signer that fails after being asked.
type opSignFailingText struct{}

func (e opSignFailingText) NewTextSigner(*crypto.PublicKey, string) (cryptomod.TextSigner, error) {
	return e, nil
}

func (opSignFailingText) SignText(*astral.Context, string) (*crypto.Signature, error) {
	return nil, errors.New("declined on the device")
}

func TestOpSignHashRefusesNetworkOrigin(t *testing.T) {
	mod := opSignModule(astral.GenerateIdentity())
	rig := startOp(t, "crypto.sign_hash?hash="+hex.EncodeToString(opSignHash), mod.OpSignHash,
		opRigOrigin(astral.OriginNetwork))

	rig.opSignExpectError(t, astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error())
	rig.opSignExpectNilOutcome(t)
}

func TestOpSignHashRejectsUndecodableHash(t *testing.T) {
	mod := opSignModule(astral.GenerateIdentity())
	rig := startOp(t, "crypto.sign_hash?hash=zz", mod.OpSignHash)

	_, want := hex.DecodeString("zz")
	rig.opSignExpectError(t, want.Error())
	rig.opSignExpectNilOutcome(t)
}

func TestOpSignHashRejectsMalformedKey(t *testing.T) {
	mod := opSignModule(astral.GenerateIdentity())
	rig := startOp(t, "crypto.sign_hash?hash="+hex.EncodeToString(opSignHash)+"&key=not-a-key", mod.OpSignHash)

	rig.opSignExpectError(t, "invalid format")
	rig.opSignExpectNilOutcome(t)
}

// note: TestOpSignHashSignsUnderTheCallersKey: with no key argument the op signs
// under the caller's own key.
func TestOpSignHashSignsUnderTheCallersKey(t *testing.T) {
	caller := astral.GenerateIdentity()
	mod := opSignModule(astral.GenerateIdentity())
	mod.AddEngine(&localEngine{key: secp256k1.FromIdentity(caller)})
	rig := startOp(t, "crypto.sign_hash?hash="+hex.EncodeToString(opSignHash), mod.OpSignHash,
		opRigCaller(caller), opRigOrigin(astral.OriginLocal))

	rig.opSignExpectLocal(t)
	rig.opSignExpectNilOutcome(t)
}

// note: TestOpSignHashRefusesAForeignKey: a key argument naming an identity the
// caller may not sudo to is refused before any engine signs.
func TestOpSignHashRefusesAForeignKey(t *testing.T) {
	other := astral.GenerateIdentity()
	mod := opSignModule(astral.GenerateIdentity())
	engine := &localEngine{key: secp256k1.FromIdentity(other)}
	mod.AddEngine(engine)
	rig := startOp(t, "crypto.sign_hash?hash="+hex.EncodeToString(opSignHash)+"&key="+opSignKeyArg(t, other), mod.OpSignHash)

	rig.opSignExpectError(t, cryptomod.ErrForeignKey.Error())
	rig.opSignExpectNilOutcome(t)
	if calls := engine.calls.Load(); calls != 0 {
		t.Fatalf("engine signed %d times for a refused caller", calls)
	}
}

// note: TestOpSignHashSignsUnderASudoKey: a key argument naming an identity the
// caller may sudo to signs under that key.
func TestOpSignHashSignsUnderASudoKey(t *testing.T) {
	caller := astral.GenerateIdentity()
	user := astral.GenerateIdentity()
	mod := opSignModule(astral.GenerateIdentity())
	mod.Auth.(*sudoTable).pairs[[2]string{caller.String(), user.String()}] = true
	mod.AddEngine(&localEngine{key: secp256k1.FromIdentity(user)})
	rig := startOp(t, "crypto.sign_hash?hash="+hex.EncodeToString(opSignHash)+"&key="+opSignKeyArg(t, user), mod.OpSignHash,
		opRigCaller(caller))

	rig.opSignExpectLocal(t)
	rig.opSignExpectNilOutcome(t)
}

func TestOpSignHashReportsNoSigner(t *testing.T) {
	mod := opSignModule(astral.GenerateIdentity())
	rig := startOp(t, "crypto.sign_hash?hash="+hex.EncodeToString(opSignHash), mod.OpSignHash)

	rig.opSignExpectError(t, cryptomod.ErrUnsupported.Error())
	rig.opSignExpectNilOutcome(t)
}

func TestOpSignHashReportsSignerFailure(t *testing.T) {
	mod := opSignModule(astral.GenerateIdentity())
	mod.AddEngine(&failingHashSigner{})
	rig := startOp(t, "crypto.sign_hash?hash="+hex.EncodeToString(opSignHash), mod.OpSignHash)

	rig.opSignExpectError(t, "declined on the device")
	rig.opSignExpectNilOutcome(t)
}

// note: TestOpSignHashReauthorizesAStreamedKey: a key streamed mid-batch is
// acknowledged, and the next hash is refused when the caller may not sign under
// that key.
func TestOpSignHashReauthorizesAStreamedKey(t *testing.T) {
	caller := astral.GenerateIdentity()
	other := astral.GenerateIdentity()
	mod := opSignModule(astral.GenerateIdentity())
	mod.AddEngine(&localEngine{key: secp256k1.FromIdentity(caller)})
	foreign := &localEngine{key: secp256k1.FromIdentity(other)}
	mod.AddEngine(foreign)
	rig := startOp(t, "crypto.sign_hash", mod.OpSignHash, opRigCaller(caller))

	hash := crypto.Hash(opSignHash)
	rig.opSignSend(t, &hash)
	rig.opSignExpectLocal(t)

	rig.opSignSend(t, secp256k1.FromIdentity(other))
	rig.opSignExpectAck(t)

	rig.opSignSend(t, &hash)
	rig.opSignExpectError(t, cryptomod.ErrForeignKey.Error())
	if calls := foreign.calls.Load(); calls != 0 {
		t.Fatalf("engine signed %d times under a refused key", calls)
	}

	rig.opSignExpectEnd(t)
}

func TestOpSignHashReportsUnexpectedObject(t *testing.T) {
	mod := opSignModule(astral.GenerateIdentity())
	rig := startOp(t, "crypto.sign_hash", mod.OpSignHash)

	unexpected := astral.String8("x")
	rig.opSignSend(t, &unexpected)
	rig.opSignExpectError(t, astral.NewErrUnexpectedObject(&unexpected).Error())

	rig.opSignExpectEnd(t)
}

func TestOpSignHashEndsOnClosedInput(t *testing.T) {
	mod := opSignModule(astral.GenerateIdentity())
	rig := startOp(t, "crypto.sign_hash", mod.OpSignHash)

	if err := rig.raw.Close(); err != nil {
		t.Fatalf("close input: %v", err)
	}
	rig.opSignExpectNilOutcome(t)
}

func TestOpSignTextRefusesNetworkOrigin(t *testing.T) {
	mod := opSignModule(astral.GenerateIdentity())
	rig := startOp(t, "crypto.sign_text?text=hello", mod.OpSignText, opRigOrigin(astral.OriginNetwork))

	rig.opSignExpectError(t, astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error())
	rig.opSignExpectNilOutcome(t)
}

func TestOpSignTextRejectsMalformedKey(t *testing.T) {
	mod := opSignModule(astral.GenerateIdentity())
	rig := startOp(t, "crypto.sign_text?text=hello&key=not-a-key", mod.OpSignText)

	rig.opSignExpectError(t, "invalid format")
	rig.opSignExpectNilOutcome(t)
}

// note: TestOpSignTextSignsUnderTheCallersKey: with no key argument the op signs
// under the caller's own key.
func TestOpSignTextSignsUnderTheCallersKey(t *testing.T) {
	caller := astral.GenerateIdentity()
	mod := opSignModule(astral.GenerateIdentity())
	mod.AddEngine(&localEngine{key: secp256k1.FromIdentity(caller)})
	rig := startOp(t, "crypto.sign_text?text=hello", mod.OpSignText,
		opRigCaller(caller), opRigOrigin(astral.OriginLocal))

	rig.opSignExpectLocal(t)
	rig.opSignExpectNilOutcome(t)
}

func TestOpSignTextReportsNoSigner(t *testing.T) {
	mod := opSignModule(astral.GenerateIdentity())
	rig := startOp(t, "crypto.sign_text?text=hello", mod.OpSignText)

	rig.opSignExpectError(t, cryptomod.ErrUnsupported.Error())
	rig.opSignExpectNilOutcome(t)
}

func TestOpSignTextReportsSignerFailure(t *testing.T) {
	mod := opSignModule(astral.GenerateIdentity())
	mod.AddEngine(opSignFailingText{})
	rig := startOp(t, "crypto.sign_text?text=hello", mod.OpSignText)

	rig.opSignExpectError(t, "declined on the device")
	rig.opSignExpectNilOutcome(t)
}

// note: TestOpSignTextRefusesTheNodesKey: a caller wearing the node's identity does
// not sign under the node's key on the self branch.
func TestOpSignTextRefusesTheNodesKey(t *testing.T) {
	node := astral.GenerateIdentity()
	mod := opSignModule(node)
	engine := &localEngine{key: secp256k1.FromIdentity(node)}
	mod.AddEngine(engine)
	rig := startOp(t, "crypto.sign_text?text=hello", mod.OpSignText, opRigCaller(node))

	rig.opSignExpectError(t, cryptomod.ErrNodeKeyNotSignable.Error())
	rig.opSignExpectNilOutcome(t)
	if calls := engine.calls.Load(); calls != 0 {
		t.Fatalf("engine signed %d times under the node's key", calls)
	}
}

// note: TestOpSignTextReauthorizesAStreamedKey: a key streamed mid-batch is
// acknowledged, and the next text is refused when the caller may not sign
// under that key.
func TestOpSignTextReauthorizesAStreamedKey(t *testing.T) {
	caller := astral.GenerateIdentity()
	other := astral.GenerateIdentity()
	mod := opSignModule(astral.GenerateIdentity())
	mod.AddEngine(&localEngine{key: secp256k1.FromIdentity(caller)})
	foreign := &localEngine{key: secp256k1.FromIdentity(other)}
	mod.AddEngine(foreign)
	rig := startOp(t, "crypto.sign_text", mod.OpSignText, opRigCaller(caller))

	text := astral.String8("x")
	rig.opSignSend(t, &text)
	rig.opSignExpectLocal(t)

	rig.opSignSend(t, secp256k1.FromIdentity(other))
	rig.opSignExpectAck(t)

	rig.opSignSend(t, &text)
	rig.opSignExpectError(t, cryptomod.ErrForeignKey.Error())
	if calls := foreign.calls.Load(); calls != 0 {
		t.Fatalf("engine signed %d times under a refused key", calls)
	}

	rig.opSignExpectEnd(t)
}

func TestOpSignTextSignsStreamedText(t *testing.T) {
	caller := astral.GenerateIdentity()
	mod := opSignModule(astral.GenerateIdentity())
	mod.AddEngine(&localEngine{key: secp256k1.FromIdentity(caller)})
	rig := startOp(t, "crypto.sign_text", mod.OpSignText, opRigCaller(caller))

	text := astral.String16("hi")
	rig.opSignSend(t, &text)
	rig.opSignExpectLocal(t)

	rig.opSignExpectEnd(t)
}

func TestOpSignTextReportsUnexpectedObject(t *testing.T) {
	mod := opSignModule(astral.GenerateIdentity())
	rig := startOp(t, "crypto.sign_text", mod.OpSignText)

	unexpected := astral.Ack{}
	rig.opSignSend(t, &unexpected)
	rig.opSignExpectError(t, astral.NewErrUnexpectedObject(&unexpected).Error())

	rig.opSignExpectEnd(t)
}

func TestOpSignTextEndsOnClosedInput(t *testing.T) {
	mod := opSignModule(astral.GenerateIdentity())
	rig := startOp(t, "crypto.sign_text", mod.OpSignText)

	if err := rig.raw.Close(); err != nil {
		t.Fatalf("close input: %v", err)
	}
	rig.opSignExpectNilOutcome(t)
}
