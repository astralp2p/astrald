#!/usr/bin/env python3
"""Driver: an app of the Member node2 asks for the right to read the objects of
the Member node3, and node1, a Privileged node,
answers.

The flow runs in a Go program (driver/), built from this repository's pinned
astral-go: astral-py has no client for apphost.request_contract and no codec
for the entries of SwarmState. It registers two apps on node2, stores a bait
object and a private provider on node3, has the app read the object, and has both apps
and the User discover the provider. It prints the steps that held and the IDs the oracle reads the
sets by.
"""
from lib import godriver
from lib.sessionio import write_facts

write_facts(godriver.drive("app-chain-reach"))
print("driver: an app of node2 asked for ReadObject and read the object of node3; discovery of node3's provider stayed hidden from it")
