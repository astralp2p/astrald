#!/usr/bin/env python3
"""Oracle: a link whose root is a trusted member grants ReadObject at hop 1,
and the same link whose root is a plain member grants nothing.

The judgement is the Go program's, in driver/. After node2 restarts, it
waits for node1's set to hold both links, reads node1's bait as node2 (the
trusted root's link) and as jp-leaf (the plain root's link), and holds the
reads against what the driver recorded before the entries were planted.
"""
from lib import godriver

godriver.verify("chain-root-roles")
