#!/usr/bin/env python3
"""While node2 is stopped: a provider app registers on node1.

The runner runs this between stopping node2 and starting it again. A mesh app
(lib/meshapps.py) serving `hello` registers on node1 and advertises `m2-late`.
node2 is not linked, so node1 adds the app's hosted identity contract to its
swarm state while node2 cannot follow it. It writes no facts: the oracle reads
the app's state.
"""
from lib import apps, meshapps
from lib.sessionio import load

PREFIX = "m2-late"

nodes = load()["nodes"]
meshapps.spawn(PREFIX, nodes, ["node1"], service=PREFIX, period=0)
app = apps.get(meshapps.app_name(PREFIX, "node1"))
# why not wait_ready: the follow's boundary waits on node2, which is down
state = app.wait_state(lambda s: s.get("registered_at") and s.get("advertised_at"),
                       timeout=30)
print(f"while_down: app {state['app'][:12]}… registered on node1 while node2 is "
      f"down")
