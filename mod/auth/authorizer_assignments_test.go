package auth

import (
	"bytes"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

func authorizerAssignmentsEncode(t *testing.T, a AuthorizerAssignments) []byte {
	t.Helper()

	var buf bytes.Buffer
	n, err := a.WriteTo(&buf)
	if err != nil {
		t.Fatalf("WriteTo err = %v; want nil", err)
	}
	if n != int64(buf.Len()) {
		t.Fatalf("WriteTo n = %d; want %d written bytes", n, buf.Len())
	}

	return buf.Bytes()
}

func TestAuthorizerAssignmentsRoundTrip(t *testing.T) {
	actor := astral.GenerateIdentity()
	in := AuthorizerAssignments{Assignments: []*auth.AuthorizerAssignment{{
		Action:   "test.action",
		Endpoint: "https://authz.example/a",
		Actor:    actor,
		Timeout:  astral.Duration(5 * time.Second),
	}}}

	data := authorizerAssignmentsEncode(t, in)

	var out AuthorizerAssignments
	n, err := out.ReadFrom(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("ReadFrom err = %v; want nil", err)
	}
	if n != int64(len(data)) {
		t.Fatalf("ReadFrom n = %d; want %d", n, len(data))
	}

	if len(out.Assignments) != 1 {
		t.Fatalf("ReadFrom decoded %d assignments; want 1", len(out.Assignments))
	}

	got := out.Assignments[0]
	if got.Action != "test.action" || got.Endpoint != "https://authz.example/a" ||
		!got.Actor.IsEqual(actor) || got.Timeout != astral.Duration(5*time.Second) {
		t.Fatalf("ReadFrom = %+v; want Action test.action, Endpoint https://authz.example/a, Actor %v, Timeout 5s", got, actor)
	}
}

func TestAuthorizerAssignmentsRoundTripEmpty(t *testing.T) {
	data := authorizerAssignmentsEncode(t, AuthorizerAssignments{})

	var out AuthorizerAssignments
	if _, err := out.ReadFrom(bytes.NewReader(data)); err != nil {
		t.Fatalf("ReadFrom err = %v; want nil", err)
	}

	if len(out.Assignments) != 0 {
		t.Fatalf("ReadFrom decoded %d assignments; want 0", len(out.Assignments))
	}
}

func TestAuthorizerAssignmentsReadFromTruncated(t *testing.T) {
	data := authorizerAssignmentsEncode(t, AuthorizerAssignments{Assignments: []*auth.AuthorizerAssignment{{
		Action:   "test.action",
		Endpoint: "https://authz.example/a",
		Actor:    astral.GenerateIdentity(),
		Timeout:  astral.Duration(5 * time.Second),
	}}})

	var out AuthorizerAssignments
	if _, err := out.ReadFrom(bytes.NewReader(data[:len(data)/2])); err == nil {
		t.Fatal("ReadFrom of a truncated encoding err = nil; want an error")
	}
}
