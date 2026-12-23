package main

import (
	"os"
	"testing"
)

// swapStdin installs the read end of a pipe as os.Stdin for the test.
//
// why: the reader of a pipe is not a terminal, which is the one branch of the
// format helpers a unit test can reach; the terminal branch needs a pty.
// note: os.Stdin and os.Stdout are process globals, so these tests never run in parallel.
func swapStdin(t *testing.T) {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}

	saved := os.Stdin
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = saved
		r.Close()
		w.Close()
	})
}

// swapStdout installs the write end of a pipe as os.Stdout for the test.
func swapStdout(t *testing.T) {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}

	saved := os.Stdout
	os.Stdout = w
	t.Cleanup(func() {
		os.Stdout = saved
		r.Close()
		w.Close()
	})
}

// TestInputFormatIsEmptyWhenStdinIsNotATerminal proves piped input gets no format, even with a
// default input format in the environment, so a binary stream is not decoded as text.
func TestInputFormatIsEmptyWhenStdinIsNotATerminal(t *testing.T) {
	t.Setenv(EnvDefaultIn, "json")
	swapStdin(t)

	if got := inputFormat(); got != "" {
		t.Fatalf("inputFormat() = %q, want empty for a piped stdin", got)
	}
}

// TestOutputFormatIsEmptyWhenStdoutIsNotATerminal proves redirected output gets no format, even
// with a default output format in the environment, so a binary stream is not rendered.
func TestOutputFormatIsEmptyWhenStdoutIsNotATerminal(t *testing.T) {
	t.Setenv(EnvDefaultOut, "json")
	swapStdout(t)

	if got := outputFormat(); got != "" {
		t.Fatalf("outputFormat() = %q, want empty for a piped stdout", got)
	}
}
