package main

import "testing"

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

// TestFollowerClientIsTheUsersOnlyWithAnAnswerer: with no answerer in the
// environment the app follows as itself, with one it follows as the User.
func TestFollowerClientIsTheUsersOnlyWithAnAnswerer(t *testing.T) {
	if c := followerClient(env{}); c != nil {
		t.Fatalf("follower without an answerer: %v; want the app's own", c)
	}
	if c := followerClient(env{answerEndpoint: "tcp:127.0.0.1:1", answerToken: "user"}); c == nil {
		t.Fatal("no follower with an answerer; want the User's")
	}
}
