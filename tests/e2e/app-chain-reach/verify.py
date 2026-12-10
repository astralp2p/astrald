#!/usr/bin/env python3
"""Oracle: the app reads node3's object and finds node3's provider through
node1 → node2 → app, and no other app of node2 does.

The judgement is the Go program's, in driver/. It reads the set of each node
and checks the chain of the request, then runs the story again with fresh
identities and holds each step of that run.
"""
from lib import godriver
from lib.sessionio import load

STEPS = ["refused_before_request", "request_answered", "read_through_chain", "control_refused",
         "discovery_hidden_before_request", "discovery_request_answered", "discovery_through_chain",
         "discovery_control_hidden"]

facts = load()["facts"].get("app_chain_reach", {})
missing = [s for s in STEPS if not facts.get("held", {}).get(s)]
assert not missing, f"steps that did not hold: {missing}"

godriver.verify("app-chain-reach")
