#!/usr/bin/env python3
"""Oracle: node2 dropped the foreign entry and never passed it on, and the
answer of the expelled approver stays and builds no contract.

The judgement is the Go program's, in driver/: it reads each node's own set of
SwarmState entries and the files of node2.
"""
from lib import godriver

godriver.verify("swarm-admission-drop")
