#!/usr/bin/env python3
"""Oracle: a token-less session set up claimer and joined joiner, and reaches
nothing else of the claimed node."""
from lib.sessionio import load

# The step-by-step setup ops; the tokenless list refuses them with denied.
STEP_BY_STEP = ("bip137sig.new_entropy", "bip137sig.seed", "bip137sig.derive_key",
                "crypto.public_key", "objects.store", "auth.sign_contract")

# Ops the E2E tokenless list admits on the claimed node, and ops it refuses
# with denied.
ADMITTED = ("user.info", "apphost.register", "user.derive_identity")
DENIED = ("shell.spec", "apphost.list_tokens")


def main():
    doc = load()
    nodes, facts = doc["nodes"], doc["facts"]["token_less_setup"]
    claimer, joiner = nodes["claimer"], nodes["joiner"]

    u = facts["unclaimed"]
    assert u["user.info"].get("state") == "fresh", (
        f"token-less user.info on the unclaimed node: {u['user.info']}; want state fresh")
    for op in STEP_BY_STEP:
        assert u[op]["refused"] and u[op]["detail"].startswith("Denied"), (
            f"token-less {op} on the unclaimed node: {u[op]['detail']} — want denied")

    c = facts["claim"]
    assert c["words"] == 24, f"user.derive_identity -generate answered {c['words']} words"
    assert c["preview"] == c["claimed"], (
        f"previewed {c['preview']}, claimed {c['claimed']} — the preview is not the claim")
    assert c["mnemonic_in_claim"] == "", "user.bootstrap echoed the words the caller sent"
    assert c["token"], "user.bootstrap answered no token"
    assert c["token_whoami"] == c["claimed"], (
        f"the bootstrap token authenticates as {c['token_whoami']}, not the User {c['claimed']}")

    for op in ADMITTED:
        r = facts["probes"][op]
        assert not r["refused"], f"token-less {op} on the claimed node: {r['detail']}"
    for op in DENIED:
        r = facts["probes"][op]
        assert r["refused"] and r["detail"].startswith("Denied"), (
            f"token-less {op} on the claimed node: {r['detail']} — want denied")

    a = facts["app"]
    assert a["list_tokens_refused"], (
        f"the app registered for {a['app']} without a token listed tokens: "
        f"{a['list_tokens']} — an app holds no admin right")
    assert a["whoami"] == a["app"], (
        f"an empty caller from the app's session reads as {a['whoami']}, not the app {a['app']}")
    assert a["whoami"] != claimer["identity"], "an empty caller with a token acts as the node"

    j = facts["join"]
    assert j["before"].get("state") == "fresh", (
        f"joiner answered user.info before the join: {j['before']}; want state fresh")
    assert not j["joined"]["refused"], f"user.join: {j['joined']['detail']}"
    # why the carrier too: claimer holds the swarm manager role from the User, and a
    # join for no power beyond the member role is proposed and issued by the carrier
    # node (proposeJoin, mod/user/src/join_filing.go), so the User roots it by the
    # carrier's membership; a join for more would be the User's.
    assert j["issuer"] in (c["claimed"], claimer["identity"]) and j["subject"] == joiner["identity"], (
        f"joiner's contract {j['issuer']} -> {j['subject']}; want the User "
        f"{c['claimed']} or the carrier {claimer['identity']} -> {joiner['identity']}")
    assert j["user_after"] == j["issuer"], (
        f"joiner's active contract is issued by {j['user_after'] or j['after']['detail']}, "
        f"not by {j['issuer']}, whose membership it took")
    assert j["issuer"] == c["claimed"] or j["rooted_in_user"] >= 1, (
        f"joiner's contract is the carrier's, and the joiner holds no membership of the "
        f"carrier by the User {c['claimed']}: the join is not rooted in the User")
    assert j["again_anon"]["refused"] and "node already claimed" in j["again_anon"]["detail"], (
        f"a token-less user.join on the claimed joiner: {j['again_anon']['detail']}")
    assert j["again"]["refused"] and "node already claimed" in j["again"]["detail"], (
        f"user.join with joiner's token on the claimed joiner: {j['again']['detail']}")

    print("oracle: preview = claim, token is the User, tokenless list holds; "
          "joiner joined the User's swarm and refuses a second join")


main()
