# sys-device-facts

An app on node1 follows the native service `sys` across the swarm and holds the
device facts of both nodes.

- **env** node · **start** `two-nodes` · **saves** —
- **driver** `script.py` — runs `driver/` (Go, this repository's astral-go). It
  registers an app on node1 and waits until node2 names node1 as the app's host.
  The steps: a swarm follow of `sys` holds one offering of each node, by the
  node's identity and with every attachment that is always present
  (`both_nodes_offered`); an entry for `sys` in node2's private list removes
  node2's offering and leaves node1's (`hidden_leaves`); without the entry it is
  back (`shown_returns`). The driver clears the private list when it ends.
- **oracle** `verify.py` — every step held, plus one discovery of its own with a
  fresh app: it finds both nodes again.

The test builds stamp no device class, so both nodes offer `unknown`. The update
rules run on a fake clock in `mod/sys/src/device/provider_test.go` and
`mod/sys/src/power/meter_test.go`, and a change that crosses a link in
`mod/sys/src/device_node_test.go`.

The flow is in Go because astral-py does not know the attachment types.
Spec: `.ai/system/protocols/sys/README.md`.
