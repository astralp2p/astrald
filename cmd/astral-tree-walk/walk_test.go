package main

import (
	"errors"
	"io"
	"os"
	"testing"

	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
)

// walkFakeNode implements Get and Sub; the embedded nil tree.Node panics on any other method.
type walkFakeNode struct {
	tree.Node
	value  astral.Object
	getErr error
	subErr error
	subs   map[string]tree.Node
}

func (n *walkFakeNode) Get(_ *astral.Context, _ bool) (<-chan astral.Object, error) {
	if n.getErr != nil {
		return nil, n.getErr
	}

	ch := make(chan astral.Object, 1)
	if n.value != nil {
		ch <- n.value
	}
	close(ch)

	return ch, nil
}

func (n *walkFakeNode) Sub(_ *astral.Context) (map[string]tree.Node, error) {
	if n.subErr != nil {
		return nil, n.subErr
	}

	return n.subs, nil
}

// walkNoTextObject is an object that does not implement encoding.TextMarshaler.
type walkNoTextObject struct{}

// astral:blueprint-ignore
func (*walkNoTextObject) ObjectType() string { return "test.no_text" }

func (*walkNoTextObject) WriteTo(io.Writer) (int64, error) { return 0, nil }

func (*walkNoTextObject) ReadFrom(io.Reader) (int64, error) { return 0, nil }

// walkCapture runs walk on node with os.Stdout redirected to a pipe and returns what it printed.
func walkCapture(t *testing.T, node tree.Node) (string, error) {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}

	saved := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = saved }()

	// why: the reader runs concurrently so output larger than the pipe buffer cannot block walk
	done := make(chan []byte, 1)
	go func() {
		data, _ := io.ReadAll(r)
		done <- data
	}()

	walkErr := walk(astral.NewContext(nil), node, nil)

	os.Stdout = saved
	_ = w.Close()
	out := <-done
	_ = r.Close()

	return string(out), walkErr
}

func TestWalkPrintsChildrenSortedAndIndented(t *testing.T) {
	root := &walkFakeNode{subs: map[string]tree.Node{
		"b": &walkFakeNode{value: astral.NewString8("two")},
		"a": &walkFakeNode{value: astral.NewString8("one")},
	}}

	out, err := walkCapture(t, root)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}

	want := "\n" +
		"  a = \"one\" [string8]\n" +
		"  b = \"two\" [string8]\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestWalkIndentsNestedNodesByDepth(t *testing.T) {
	root := &walkFakeNode{subs: map[string]tree.Node{
		"a": &walkFakeNode{subs: map[string]tree.Node{
			"c": &walkFakeNode{value: astral.NewString8("leaf")},
		}},
	}}

	out, err := walkCapture(t, root)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}

	want := "\n" +
		"  a\n" +
		"    c = \"leaf\" [string8]\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestWalkGetErrorPrintsNameAndContinues(t *testing.T) {
	root := &walkFakeNode{subs: map[string]tree.Node{
		"a": &walkFakeNode{
			getErr: errors.New("get failed"),
			subs: map[string]tree.Node{
				"c": &walkFakeNode{value: astral.NewString8("kept")},
			},
		},
		"b": &walkFakeNode{value: astral.NewString8("two")},
	}}

	out, err := walkCapture(t, root)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}

	want := "\n" +
		"  a\n" +
		"    c = \"kept\" [string8]\n" +
		"  b = \"two\" [string8]\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestWalkSubErrorIsReturned(t *testing.T) {
	errX := errors.New("sub failed")
	root := &walkFakeNode{subs: map[string]tree.Node{
		"a": &walkFakeNode{subErr: errX},
		"b": &walkFakeNode{value: astral.NewString8("never printed")},
	}}

	out, err := walkCapture(t, root)
	if !errors.Is(err, errX) {
		t.Fatalf("walk error = %v, want %v", err, errX)
	}

	want := "\n  a\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestWalkObjectWithoutTextMarshalerPrintsDataPlaceholder(t *testing.T) {
	root := &walkFakeNode{subs: map[string]tree.Node{
		"a": &walkFakeNode{value: &walkNoTextObject{}},
	}}

	out, err := walkCapture(t, root)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}

	want := "\n  a = \"[data]\" [test.no_text]\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestWalkNilObjectPrintsNameOnly(t *testing.T) {
	root := &walkFakeNode{subs: map[string]tree.Node{
		"a": &walkFakeNode{value: &astral.Nil{}},
	}}

	out, err := walkCapture(t, root)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}

	want := "\n  a\n"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}
