#!/usr/bin/env python3
"""Driver: records node3's restart count before the runner stops it.

The runner then stops node3, `while_down.py` has the User expel node3 on
node1, and node3 starts again.
"""
from lib.sessionio import load, write_facts


def main():
    node3 = load()["nodes"]["node3"]
    restarts = node3.get("restarts") or 0
    write_facts({"push_subject_offline": {"node3_restarts_before": restarts}})
    print(f"driver: node3 restarted {restarts} times before the expel")


main()
