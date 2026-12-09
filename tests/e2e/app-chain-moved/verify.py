#!/usr/bin/env python3
"""Oracle: the moved app reads node4's object through node1 → node3 → app, and
the chain it left on node2 stays in every set.

The judgement is the Go program's, in driver/. It reads the set of each node
and checks both chains, then runs the story again with fresh identities and
holds each step of that run.
"""
from lib import godriver
from lib.sessionio import load

STEPS = ["old_request_answered", "old_read_through_chain", "moved_is_a_new_identity",
         "moved_refused_before_request", "moved_request_answered",
         "moved_request_is_fresh", "moved_read_through_chain"]

facts = load()["facts"].get("app_chain_moved", {})
missing = [s for s in STEPS if not facts.get("held", {}).get(s)]
assert not missing, f"steps that did not hold: {missing}"

godriver.verify("app-chain-moved")
