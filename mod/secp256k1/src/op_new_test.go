package secp256k1

import (
	"bytes"
	"errors"
	"io"
	"testing"

	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
)

// callOpNew routes one secp256k1.new query to OpNew and returns the first object it sends.
//
// why: OpNew reads no module state, so a bare Module serves. The op writes into a pipe and
// is read to EOF, so the op has returned before the helper does.
func callOpNew(t *testing.T) astral.Object {
	t.Helper()

	op, err := routing.NewOp((&Module{}).OpNew)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	outReader, outWriter := io.Pipe()
	caller := astral.GenerateIdentity()
	q := astral.Launch(query.New(caller, caller, "secp256k1.new", nil))

	in, err := op.RouteQuery(astral.NewContext(nil), q, outWriter)
	if err != nil {
		t.Fatalf("route secp256k1.new: %v", err)
	}
	defer in.Close()
	defer outReader.Close()

	receiver := channel.NewReceiver(outReader)

	object, err := receiver.Receive()
	if err != nil {
		t.Fatalf("receive: %v", err)
	}

	if _, err := receiver.Receive(); !errors.Is(err, io.EOF) {
		t.Fatalf("second receive err = %v; want %v", err, io.EOF)
	}

	return object
}

func TestOpNewSendsOneFreshPrivateKey(t *testing.T) {
	key, ok := callOpNew(t).(*cryptoapi.PrivateKey)
	if !ok {
		t.Fatalf("secp256k1.new sent a %T; want *crypto.PrivateKey", key)
	}

	if key.Type != secp256k1api.KeyType || len(key.Key) != 32 {
		t.Fatalf("secp256k1.new key = type %q, %d bytes; want type %q, 32 bytes", key.Type, len(key.Key), secp256k1api.KeyType)
	}
}

func TestOpNewReturnsDifferentKeyPerCall(t *testing.T) {
	first, ok1 := callOpNew(t).(*cryptoapi.PrivateKey)
	second, ok2 := callOpNew(t).(*cryptoapi.PrivateKey)
	if !ok1 || !ok2 {
		t.Fatalf("secp256k1.new sent %T and %T; want *crypto.PrivateKey twice", first, second)
	}

	if bytes.Equal(first.Key, second.Key) {
		t.Fatalf("two secp256k1.new calls returned the same key %x; want different keys", first.Key)
	}
}
