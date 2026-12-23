package main

import (
	"bytes"
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

func TestGreetingObjectType(t *testing.T) {
	if got := (&Greeting{}).ObjectType(); got != "astral_hello.greeting" {
		t.Fatalf("ObjectType() = %q, want %q", got, "astral_hello.greeting")
	}
}

func TestGreetingRoundTrip(t *testing.T) {
	in := Greeting{Recipient: astral.String8("a"), Message: astral.String16("hi")}

	var buf bytes.Buffer
	wn, err := in.WriteTo(&buf)
	if err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if wn != int64(buf.Len()) {
		t.Fatalf("WriteTo returned %d, buffer holds %d bytes", wn, buf.Len())
	}

	var out Greeting
	rn, err := out.ReadFrom(&buf)
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if rn != wn {
		t.Fatalf("ReadFrom consumed %d bytes, WriteTo wrote %d", rn, wn)
	}
	if out != in {
		t.Fatalf("round trip = %+v, want %+v", out, in)
	}
	if buf.Len() != 0 {
		t.Fatalf("%d bytes left unread", buf.Len())
	}
}

func TestGreetingReadFromTruncated(t *testing.T) {
	var buf bytes.Buffer
	if _, err := (Greeting{Recipient: "a", Message: "hi"}).WriteTo(&buf); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}

	encoded := buf.Bytes()
	for _, n := range []int{0, 1, len(encoded) - 1} {
		var out Greeting
		if _, err := out.ReadFrom(bytes.NewReader(encoded[:n])); err == nil {
			t.Fatalf("ReadFrom of %d of %d bytes: want error, got nil", n, len(encoded))
		}
	}
}
