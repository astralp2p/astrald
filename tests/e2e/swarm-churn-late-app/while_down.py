#!/usr/bin/env python3
"""While node2 is down: register the `f3-late` mesh app on node1.

The app serves service `f3`, as the chain's other apps, so every app's
follow reports it, and asks its host for discovery of it while the User
answers on node1, as they do. The script waits until the app registered its handler and
advertised, then LINGER seconds more, so node2 returns long after the
registration and learns the app only through its swarm follow. It writes no
facts: the oracle reads the late app's identity from its state file.
"""
import time

from lib import apps, meshapps
from lib.sessionio import load

PREFIX = "f3"
# why 12 s: node2 stays down well after the registration, so it learns the app
# only through its swarm follow of node1 once it returns (ticket qArE8Rfm7T)
LINGER = 12.0

doc = load()
node1 = doc["nodes"]["node1"]
argv = meshapps.serve_argv(PREFIX, period=1.0, keep_removed=True)
app = apps.spawn(meshapps.app_name(PREFIX, "late"), [meshapps.binary(), *argv],
                 env={**meshapps.node_env(node1),
                      **meshapps.answer_env(node1, doc["facts"]["user_token"])})
state = app.wait_state(lambda s: bool(s.get("registered_at") and s.get("advertised_at")),
                       timeout=30)
time.sleep(LINGER)
print(f"while_down: the late app {state['app']} registered on node1 and advertised "
      f"{LINGER:.0f} s before node2 returns")
