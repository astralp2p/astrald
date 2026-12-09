#!/usr/bin/env python3
"""Driver: records node3's restart count and the identity node1 will file an
expel request for, before the runner stops node3.

The runner then stops node3, `while_down.py` has node1 file the request, and
node3 starts again.

why the subject: the identity of the secp256k1 private key 1 is a valid
identity that no node of the swarm runs under, so the request names nobody the
swarm holds, and nothing answers it.
"""
from lib.sessionio import load, write_facts

SUBJECT = "0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798"


def main():
    node3 = load()["nodes"]["node3"]
    restarts = node3.get("restarts") or 0
    write_facts({"swarm_state_sync": {"node3_restarts_before": restarts,
                                      "subject": SUBJECT}})
    print(f"driver: node3 restarted {restarts} times before the request")


main()
