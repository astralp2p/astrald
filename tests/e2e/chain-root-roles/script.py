#!/usr/bin/env python3
"""Driver: plant two links of two roots into node2's swarm state, one each for node2 and jp-leaf.

The flow runs in a Go program (driver/), built from this repository's pinned
astral-go: astral-py has no client for apphost.request_contract and no codec
for the entries of SwarmState. It prints the facts the oracle reads.
"""
from lib import godriver
from lib.sessionio import write_facts

write_facts(godriver.drive("chain-root-roles"))
print("driver: a link from a trusted root to node2 and one from a plain root to jp-leaf are planted into node2's files")
