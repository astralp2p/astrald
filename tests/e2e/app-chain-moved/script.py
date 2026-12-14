#!/usr/bin/env python3
"""Driver: an app that reads an object of node4 through its host node2 moves to
node3, and node1, a ManageSwarm node, answers the request of its new host.

The flow runs in a Go program (driver/), built from this repository's pinned
astral-go: astral-py has no client for apphost.request_contract and no codec
for the entries of SwarmState. It registers the app on node2, has it ask for
SeeObjects and read node4's bait object, registers it again on node3 as a new
identity, and has that identity ask and read the same way. It prints the steps
that held and the IDs the oracle reads the sets by.
"""
from lib import godriver
from lib.sessionio import write_facts

write_facts(godriver.drive("app-chain-moved"))
print("driver: an app moved from node2 to node3 and read the object of node4 through a fresh request")
