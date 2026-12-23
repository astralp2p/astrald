package crypto

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/astral"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
)

// note: opVerifyHash is the hash the hash-signature cases sign and verify.
var opVerifyHash = bytes.Repeat([]byte{7}, 32)

// note: opVerifySend writes one object into the op, failing the test when the op
// stops reading.
func (rig *opRig) opVerifySend(t *testing.T, object astral.Object) {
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

// note: opVerifyExpectAck reads one answer and fails the test unless it is an ack.
func (rig *opRig) opVerifyExpectAck(t *testing.T) {
	t.Helper()

	if answer := rig.receiveOne(t); answer.ObjectType() != (&astral.Ack{}).ObjectType() {
		t.Fatalf("answer is %v (%v); want ack", answer.ObjectType(), answer)
	}
}

// note: opVerifyExpectError reads one answer and fails the test unless it is an
// error_message that contains want.
func (rig *opRig) opVerifyExpectError(t *testing.T, want string) {
	t.Helper()

	answer := rig.receiveOne(t)
	msg, ok := answer.(*astral.ErrorMessage)
	if !ok {
		t.Fatalf("answer is %v (%v); want error_message containing %q", answer.ObjectType(), answer, want)
	}
	if !strings.Contains(msg.Error(), want) {
		t.Fatalf("error_message is %q; want it to contain %q", msg.Error(), want)
	}
}

// note: opVerifyExpectEnd sends EOS, expects EOS back and a nil outcome from the op.
func (rig *opRig) opVerifyExpectEnd(t *testing.T) {
	t.Helper()

	rig.opVerifySend(t, &astral.EOS{})
	if answer := rig.receiveOne(t); answer.ObjectType() != (&astral.EOS{}).ObjectType() {
		t.Fatalf("answer to EOS is %v; want eos", answer.ObjectType())
	}
	if err := rig.opError(); err != nil {
		t.Fatalf("op returned %v; want nil", err)
	}
}

// note: opVerifyKeyText renders key as the op's key argument.
func opVerifyKeyText(t *testing.T, key *crypto.PublicKey) string {
	t.Helper()

	text, err := key.MarshalText()
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	return string(text)
}

// note: opVerifyFlipped returns a copy of signature with its last data byte changed.
func opVerifyFlipped(signature *crypto.Signature) *crypto.Signature {
	data := bytes.Clone(signature.Data)
	data[len(data)-1] ^= 0x01
	return &crypto.Signature{Scheme: signature.Scheme, Data: data}
}

func TestOpVerifyHashSignatureRejectsUndecodableHash(t *testing.T) {
	mod, _ := newSignerModule()
	rig := startOp(t, "crypto.verify_hash_signature?hash=zz", mod.OpVerifyHashSignature)

	_, want := hex.DecodeString("zz")
	rig.opVerifyExpectError(t, want.Error())
	if err := rig.opError(); err != nil {
		t.Fatalf("op returned %v; want nil", err)
	}
}

func TestOpVerifyHashSignatureRejectsMalformedKey(t *testing.T) {
	mod, _ := newSignerModule()
	rig := startOp(t, "crypto.verify_hash_signature?key=not-a-key", mod.OpVerifyHashSignature)

	rig.opVerifyExpectError(t, "invalid format")
	if err := rig.opError(); err != nil {
		t.Fatalf("op returned %v; want nil", err)
	}
}

func TestOpVerifyHashSignatureNeedsAHash(t *testing.T) {
	mod, _ := newSignerModule()
	id := newSignerIdentity()
	rig := startOp(t, "crypto.verify_hash_signature", mod.OpVerifyHashSignature)

	rig.opVerifySend(t, id.signHash(t, opVerifyHash))
	rig.opVerifyExpectError(t, "missing hash")
	rig.opVerifyExpectEnd(t)
}

// note: a valid signature is acked and an altered one is refused on one
// channel, so a refusal keeps the batch open.
func TestOpVerifyHashSignatureChecksEachSignature(t *testing.T) {
	mod, _ := newSignerModule()
	id := newSignerIdentity()
	name := "crypto.verify_hash_signature?hash=" + hex.EncodeToString(opVerifyHash) +
		"&key=" + opVerifyKeyText(t, id.public)
	rig := startOp(t, name, mod.OpVerifyHashSignature)

	signature := id.signHash(t, opVerifyHash)
	rig.opVerifySend(t, signature)
	rig.opVerifyExpectAck(t)

	rig.opVerifySend(t, opVerifyFlipped(signature))
	rig.opVerifyExpectError(t, cryptomod.ErrInvalidSignature.Error())
	rig.opVerifyExpectEnd(t)
}

func TestOpVerifyHashSignatureTakesStreamedInputs(t *testing.T) {
	mod, _ := newSignerModule()
	id := newSignerIdentity()
	rig := startOp(t, "crypto.verify_hash_signature", mod.OpVerifyHashSignature)

	hash := crypto.Hash(opVerifyHash)
	rig.opVerifySend(t, &hash)
	rig.opVerifyExpectAck(t)
	rig.opVerifySend(t, id.public)
	rig.opVerifyExpectAck(t)
	rig.opVerifySend(t, id.signHash(t, opVerifyHash))
	rig.opVerifyExpectAck(t)
	rig.opVerifyExpectEnd(t)
}

func TestOpVerifyHashSignatureReportsUnexpectedObject(t *testing.T) {
	mod, _ := newSignerModule()
	rig := startOp(t, "crypto.verify_hash_signature", mod.OpVerifyHashSignature)

	text := astral.String8("x")
	rig.opVerifySend(t, &text)
	rig.opVerifyExpectError(t, "unexpected object: "+text.ObjectType())
	rig.opVerifyExpectEnd(t)
}

// note: input closed without EOS ends the op with a nil outcome.
func TestOpVerifyHashSignatureEndsOnClosedInput(t *testing.T) {
	mod, _ := newSignerModule()
	rig := startOp(t, "crypto.verify_hash_signature", mod.OpVerifyHashSignature)

	if err := rig.raw.Close(); err != nil {
		t.Fatalf("close input: %v", err)
	}
	if err := rig.opError(); err != nil {
		t.Fatalf("op returned %v; want nil", err)
	}
}

func TestOpVerifyTextSignatureRejectsMalformedKey(t *testing.T) {
	mod, _ := newSignerModule()
	rig := startOp(t, "crypto.verify_text_signature?key=not-a-key", mod.OpVerifyTextSignature)

	rig.opVerifyExpectError(t, "invalid format")
	if err := rig.opError(); err != nil {
		t.Fatalf("op returned %v; want nil", err)
	}
}

func TestOpVerifyTextSignatureNeedsText(t *testing.T) {
	mod, _ := newSignerModule()
	id := newSignerIdentity()
	rig := startOp(t, "crypto.verify_text_signature", mod.OpVerifyTextSignature)

	rig.opVerifySend(t, id.signText("hello"))
	rig.opVerifyExpectError(t, "missing text")
	rig.opVerifyExpectEnd(t)
}

func TestOpVerifyTextSignatureAcceptsValidSignature(t *testing.T) {
	mod, _ := newSignerModule()
	id := newSignerIdentity()
	name := "crypto.verify_text_signature?text=hello&key=" + opVerifyKeyText(t, id.public)
	rig := startOp(t, name, mod.OpVerifyTextSignature)

	rig.opVerifySend(t, id.signText("hello"))
	rig.opVerifyExpectAck(t)
	rig.opVerifyExpectEnd(t)
}

func TestOpVerifyTextSignatureRejectsOtherText(t *testing.T) {
	mod, _ := newSignerModule()
	id := newSignerIdentity()
	name := "crypto.verify_text_signature?text=other&key=" + opVerifyKeyText(t, id.public)
	rig := startOp(t, name, mod.OpVerifyTextSignature)

	rig.opVerifySend(t, id.signText("hello"))
	rig.opVerifyExpectError(t, cryptomod.ErrInvalidSignature.Error())
	rig.opVerifyExpectEnd(t)
}

// note: text arrives as String8 or String16, the key as a PublicKey frame.
func TestOpVerifyTextSignatureTakesStreamedInputs(t *testing.T) {
	for _, tt := range []struct {
		name string
		text astral.Object
	}{
		{"string8", astral.NewString8("hello")},
		{"string16", astral.NewString16("hello")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mod, _ := newSignerModule()
			id := newSignerIdentity()
			rig := startOp(t, "crypto.verify_text_signature", mod.OpVerifyTextSignature)

			rig.opVerifySend(t, tt.text)
			rig.opVerifyExpectAck(t)
			rig.opVerifySend(t, id.public)
			rig.opVerifyExpectAck(t)
			rig.opVerifySend(t, id.signText("hello"))
			rig.opVerifyExpectAck(t)
			rig.opVerifyExpectEnd(t)
		})
	}
}

func TestOpVerifyTextSignatureReportsUnexpectedObject(t *testing.T) {
	mod, _ := newSignerModule()
	rig := startOp(t, "crypto.verify_text_signature", mod.OpVerifyTextSignature)

	ack := &astral.Ack{}
	rig.opVerifySend(t, ack)
	rig.opVerifyExpectError(t, "unexpected object: "+ack.ObjectType())
	rig.opVerifyExpectEnd(t)
}

// note: input closed without EOS ends the op with a nil outcome.
func TestOpVerifyTextSignatureEndsOnClosedInput(t *testing.T) {
	mod, _ := newSignerModule()
	rig := startOp(t, "crypto.verify_text_signature", mod.OpVerifyTextSignature)

	if err := rig.raw.Close(); err != nil {
		t.Fatalf("close input: %v", err)
	}
	if err := rig.opError(); err != nil {
		t.Fatalf("op returned %v; want nil", err)
	}
}
