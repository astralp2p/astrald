package main

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

// TestReadEnvReadsTheAnswerer: APP_ANSWER_ENDPOINT and APP_ANSWER_TOKEN reach
// the environment, and an environment without them names no answerer.
func TestReadEnvReadsTheAnswerer(t *testing.T) {
	t.Setenv("APP_NODE_ENDPOINT", "node")
	t.Setenv("APP_NODE_TOKEN", "token")
	t.Setenv("APP_ANSWER_ENDPOINT", "")
	t.Setenv("APP_ANSWER_TOKEN", "")
	e, err := readEnv(false)
	if err != nil {
		t.Fatal(err)
	}
	if e.answerToken != "" || e.answerEndpoint != "" {
		t.Fatalf("answerer %q at %q; want none", e.answerToken, e.answerEndpoint)
	}

	t.Setenv("APP_ANSWER_ENDPOINT", "node1")
	t.Setenv("APP_ANSWER_TOKEN", "user")
	if e, err = readEnv(false); err != nil {
		t.Fatal(err)
	}
	if e.answerEndpoint != "node1" || e.answerToken != "user" {
		t.Fatalf("answerer %q at %q; want user at node1", e.answerToken, e.answerEndpoint)
	}
}

// TestRequestDiscoveryAsksForNothingWithoutAnAnswerer: with no answerer in the
// environment the app asks for no permit, so it needs no host to answer.
func TestRequestDiscoveryAsksForNothingWithoutAnAnswerer(t *testing.T) {
	if err := requestDiscovery(astral.NewContext(nil), env{}, nil, "svc"); err != nil {
		t.Fatalf("requestDiscovery without an answerer: %v", err)
	}
}
