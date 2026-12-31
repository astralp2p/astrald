package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
)

// silentNode accepts every query and never answers it.
type silentNode struct{ id *astral.Identity }

func (n silentNode) Identity() *astral.Identity { return n.id }

func (silentNode) RouteQuery(*astral.Context, *astral.InFlightQuery, io.WriteCloser) (io.WriteCloser, error) {
	return discard{}, nil
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
func (discard) Close() error                { return nil }

// readlessNode accepts every query and never reads the question.
type readlessNode struct{ id *astral.Identity }

func (n readlessNode) Identity() *astral.Identity { return n.id }

// note: io.Pipe has no buffer, so a write into a pipe nobody reads blocks until the pipe is closed.
func (readlessNode) RouteQuery(*astral.Context, *astral.InFlightQuery, io.WriteCloser) (io.WriteCloser, error) {
	_, w := io.Pipe()
	return w, nil
}

// askerGoroutines counts the goroutines running inside the astral asker.
func askerGoroutines() int {
	buf := make([]byte, 1<<22)
	stacks := string(buf[:runtime.Stack(buf, true)])

	return strings.Count(stacks, "astralAuthorizer).Ask") + strings.Count(stacks, "auth.closeWhenDone")
}

// askWithin asks through the astral asker on node, under a context that ends after 50ms, and fails the test unless
// the question is refused within 2s and no goroutine of the asker remains.
func askWithin(t *testing.T, node astral.Node) {
	t.Helper()

	authority := astral.GenerateIdentity()
	ask := &astralAuthorizer{
		node:    node,
		resolve: func(string) (*astral.Identity, error) { return authority, nil },
		name:    "telepathy",
		path:    "auth.authorize",
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(50 * time.Millisecond)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		allow, err := ask.Ask(ctx, action(astral.GenerateIdentity()))
		if allow {
			err = fmt.Errorf("allowed")
		}
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("an unanswered question answered without an error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("an unanswered question outlived its timeout")
	}
	if n := askerGoroutines(); n != 0 {
		t.Fatalf("%d goroutines of the asker remain after Ask returned", n)
	}
}

// TestAstralAskerEndsAnUnansweredQuestionAtTheTimeout: an authority that reads the question and never answers
// refuses when the timeout ends, not later.
func TestAstralAskerEndsAnUnansweredQuestionAtTheTimeout(t *testing.T) {
	askWithin(t, silentNode{id: astral.GenerateIdentity()})
}

// TestAstralAskerEndsAnUnreadQuestionAtTheTimeout: an authority that accepts the query and never reads the
// question refuses when the timeout ends, not later.
func TestAstralAskerEndsAnUnreadQuestionAtTheTimeout(t *testing.T) {
	askWithin(t, readlessNode{id: astral.GenerateIdentity()})
}

// unreachableNode refuses to route every query with err.
type unreachableNode struct {
	id  *astral.Identity
	err error
}

func (n unreachableNode) Identity() *astral.Identity { return n.id }

func (n unreachableNode) RouteQuery(*astral.Context, *astral.InFlightQuery, io.WriteCloser) (io.WriteCloser, error) {
	return nil, n.err
}

// TestAstralAskerRefusesWhenTheQueryCannotBeRouted: the routing error reaches the caller as it is, and the
// question is not allowed.
func TestAstralAskerRefusesWhenTheQueryCannotBeRouted(t *testing.T) {
	unreachable := errors.New("unreachable")
	authority := astral.GenerateIdentity()
	asker := &astralAuthorizer{
		node:    unreachableNode{id: astral.GenerateIdentity(), err: unreachable},
		resolve: func(string) (*astral.Identity, error) { return authority, nil },
		name:    "telepathy",
		path:    "auth.authorize",
	}

	allow, err := asker.Ask(astral.NewContext(nil), action(astral.GenerateIdentity()))
	if allow {
		t.Fatal("an unroutable question was allowed")
	}
	if !errors.Is(err, unreachable) {
		t.Fatalf("error = %v; want %v", err, unreachable)
	}
}

// TestContextErrPrefersTheEndOfTheContext: a send or receive that failed because the context ended reports the
// context's error, and one that failed with the context alive reports its own.
func TestContextErrPrefersTheEndOfTheContext(t *testing.T) {
	errX := errors.New("x")

	if got := contextErr(context.Background(), errX); got != errX {
		t.Errorf("live context: error = %v; want %v", got, errX)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := contextErr(ctx, errX); !errors.Is(got, context.Canceled) {
		t.Errorf("cancelled context: error = %v; want %v", got, context.Canceled)
	}
}
