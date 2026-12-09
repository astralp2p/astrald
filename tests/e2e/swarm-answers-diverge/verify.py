#!/usr/bin/env python3
"""Oracle: both answers of the request reach every node, and so does its contract.

The judgement is the Go program's, in driver/: it reads each node's own set of
SwarmState entries. The facts say which request and which Decline the driver
saw; the oracle trusts neither as proof and reads the whole set of each node.
"""
from lib import godriver

godriver.verify("swarm-answers-diverge")
