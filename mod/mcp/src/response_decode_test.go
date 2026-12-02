package mcp

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
)

// note: responseDecodeNoJSON is an object with a binary form and no JSON form.
type responseDecodeNoJSON struct{}

// astral:blueprint-ignore
func (responseDecodeNoJSON) ObjectType() string                { return "test.no_json" }
func (responseDecodeNoJSON) WriteTo(io.Writer) (int64, error)  { return 0, nil }
func (responseDecodeNoJSON) ReadFrom(io.Reader) (int64, error) { return 0, nil }
func (responseDecodeNoJSON) MarshalJSON() ([]byte, error)      { return nil, responseDecodeErrNoJSON }

var responseDecodeErrNoJSON = errors.New("no json")

// note: responseDecodeFrames frames objs the way an op writes them to a conn.
func responseDecodeFrames(t *testing.T, objs ...astral.Object) []byte {
	t.Helper()

	var buf bytes.Buffer
	sender := channel.NewSender(&buf)
	for _, obj := range objs {
		if err := sender.Send(obj); err != nil {
			t.Fatalf("send %v: %v", obj.ObjectType(), err)
		}
	}
	return buf.Bytes()
}

// note: an unparsed object has no JSON form of its own, so it renders as its
// type and its raw payload in base64.
func TestObjectJSONRendersAnUnparsedObjectAsTypeAndPayload(t *testing.T) {
	j, err := objectJSON(&astral.UnparsedObject{Type: "x.y", Payload: []byte{1, 2}})
	if err != nil {
		t.Fatalf("objectJSON: %v", err)
	}

	if want := `{"Payload":"AQI=","Type":"x.y"}`; string(j) != want {
		t.Fatalf("rendered %s, want %s", j, want)
	}
}

// note: an object whose JSON encoding fails answers the failure and no bytes.
func TestObjectJSONAnswersTheMarshalFailure(t *testing.T) {
	j, err := objectJSON(&responseDecodeNoJSON{})

	if !errors.Is(err, responseDecodeErrNoJSON) {
		t.Fatalf("error %v, want one wrapping %v", err, responseDecodeErrNoJSON)
	}
	if j != nil {
		t.Fatalf("rendered %s alongside the failure", j)
	}
}

// note: the object cap ends the decode as complete; no EOS frame was read, so
// eos stays false and the stream is not claimed to have said it was done.
func TestDecodeObjectsStopsAtTheObjectCap(t *testing.T) {
	data := responseDecodeFrames(t, &astral.Ack{}, &astral.Ack{}, &astral.Ack{})

	stream := decodeObjects(data, 2)

	if len(stream.objs) != 2 {
		t.Fatalf("%v objects, want the cap of 2", len(stream.objs))
	}
	if !stream.complete {
		t.Fatal("a decode stopped by the cap is not complete")
	}
	if stream.eos {
		t.Fatal("a stream with no EOS frame reported eos")
	}
}

// note: a frame cut mid-body yields no object; the objects before it are kept,
// and nothing said the stream was done.
func TestDecodeObjectsKeepsTheObjectsBeforeACutFrame(t *testing.T) {
	whole := responseDecodeFrames(t, &astral.Ack{}, &astral.UnparsedObject{Type: "x.y", Payload: []byte{1, 2, 3, 4}})
	cut := whole[:len(whole)-2]

	stream := decodeObjects(cut, 10)

	if len(stream.objs) != 1 {
		t.Fatalf("%v objects, want the 1 framed whole", len(stream.objs))
	}
	obj, ok := stream.objs[0].(map[string]any)
	if !ok || obj["Type"] != (&astral.Ack{}).ObjectType() {
		t.Fatalf("decoded %v, want the ack", stream.objs[0])
	}
	if stream.eos {
		t.Fatal("a cut frame reported eos")
	}
}

// note: a NaN float64 is a registered object whose JSON encoding fails; it is
// dropped, and the objects after it are still decoded.
func TestDecodeObjectsDropsAnObjectWithNoJSONForm(t *testing.T) {
	data := responseDecodeFrames(t, astral.NewFloat64(math.NaN()), &astral.Ack{})

	stream := decodeObjects(data, 10)

	if len(stream.objs) != 1 {
		t.Fatalf("%v objects, want only the ack", len(stream.objs))
	}
	obj, ok := stream.objs[0].(map[string]any)
	if !ok || obj["Type"] != (&astral.Ack{}).ObjectType() {
		t.Fatalf("decoded %v, want the ack", stream.objs[0])
	}
	if !stream.complete {
		t.Fatal("a fully read stream is not complete")
	}
	if stream.eos {
		t.Fatal("a stream with no EOS frame reported eos")
	}
}
