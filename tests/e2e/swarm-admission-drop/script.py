#!/usr/bin/env python3
"""Driver: plant into node2's swarm state the entries a lying peer could carry.

The Go program in driver/ builds them with the keys of the scene, which no node
holds, and the User's key, which node1 holds, and writes each into node2's
/swarmstate folder with vfs.write, as the holder of node2's token. The node
rescans the folder about 1 s after a write; the runner restarts node2 after this driver
(test.toml `restart`), so Load re-checks the files at once.
"""
from lib import godriver
from lib.sessionio import write_facts

write_facts(godriver.drive("swarm-admission-drop"))
print("driver: the scene is planted into the files of node2")
