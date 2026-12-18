#!/usr/bin/env python3
"""Oracle: the guard refused the claim contract and its near misses to every
caller, and node1 is still unclaimed.

Each refusal must read as the guard's own, naming the party it refused, and
never as a missing key ("sign as ..."): a contract the guard admitted would fail
at signing, since node1 holds no key for the stranger's issuer.
"""
from lib.sessionio import load

FOREIGN = "cannot sign with another identity's key"
ISSUER = f"authorize issuer: {FOREIGN}"

GUARD = {
    "claim, stranger issuer": ISSUER,
    "claim issued by the node": "authorize issuer: cannot sign with the node's key",
    "claim issued by an app": ISSUER,
    "claim carrying an extra clause": ISSUER,
    "claim valid for a century": ISSUER,
    "claim asked by an app as itself": ISSUER,
}


def main():
    window = load()["facts"]["claim_window"]
    probes = window["probes"]
    assert set(probes) == set(GUARD), f"probes ran: {sorted(probes)}"

    for name, text in GUARD.items():
        r = probes[name]
        assert r["refused"], f"{name}: node1 signed a contract of the claim shape"
        assert text in r["detail"], f"{name}: refused with {r['detail']!r}, not the guard's {text!r}"
        assert "sign as" not in r["detail"], (
            f"{name}: {r['detail']!r} reads as a missing key, so the guard admitted it")

    u = window["unclaimed_after"]
    assert u != "claimed", f"user.info answered state {u} — a probe claimed node1"

    print(f"oracle: the guard refused {len(GUARD)} claim-shaped contracts by "
          "party; node1 is unclaimed")


main()
