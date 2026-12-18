#!/usr/bin/env python3
"""Driver: plant into node2's swarm state an app request whose window passed and
one whose window is open.

The Go program in driver/ builds them with the throwaway keys of a member and
of its app, and the User's key, which node1 holds, and writes each entry into
node2's /swarmstate folder with vfs.write, as the holder of node2's token. The
runner restarts node2 after this driver (test.toml `restart`), so its set loads
and admits the files at once.

why a plant: apphost.raise_app_request files a request that is open for an hour,
and no config or argument shortens it, so a request that reads expired is one
filed more than an hour ago.
"""
from lib import godriver
from lib.sessionio import write_facts

write_facts(godriver.drive("app-request-expired"))
print("driver: the scene is planted into the files of node2")
