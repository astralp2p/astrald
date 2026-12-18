#!/usr/bin/env python3
"""Oracle: one manager is appointed on the fresh node, the gate holds the
unclaimed node to its list, an ordinary app cannot claim, and the manager's
claim keeps the appointment.
"""
from lib.sessionio import load

NOT_FRESH = "node is not fresh"


def main():
    f = load()["facts"]["manager_setup"]
    manager = f["manager"]

    assert f["fresh"] == {"state": "fresh", "manager": ""}, f"before: {f['fresh']}"
    assert f["unclaimed"] == {"state": "unclaimed", "manager": manager}, (
        f"after the appointment: {f['unclaimed']}; want unclaimed naming {manager}")
    assert f["claimed"] == {"state": "claimed", "manager": manager}, (
        f"after the claim: {f['claimed']}; want claimed naming {manager}")

    # why two refusals: the unclaimed gate list omits sys.register_manager,
    # and on the claimed node the op itself refuses.
    second = f["second"]
    assert second["refused"] and second["detail"].startswith("Denied"), (
        f"second appointment on the unclaimed node: {second['detail']} — want denied")
    third = f["third"]
    assert third["refused"] and NOT_FRESH in third["detail"], f"third appointment: {third['detail']}"

    g = f["outside_gate"]
    assert g["refused"] and g["detail"].startswith("Denied"), (
        f"the manager's apphost.list_tokens on the unclaimed node: {g['detail']}")

    # why the node: the caller queried with the node's token, so the handler
    # answers the node's identity.
    s = f["served"]
    node_id = load()["nodes"]["managed"]["identity"]
    assert not s["refused"] and s["detail"] == node_id, (
        f"the manager serving on the unclaimed node: {s['detail']}; want {node_id}")

    # why "not permitted" and not "Denied": the gate admits the op on the
    # unclaimed node, and the op's own resolve_endpoints_action check refuses
    # both. Only a member holds that action, and an unclaimed node has none;
    # no contract carries it.
    for who, e in (("the manager", f["endpoints"]), ("an ordinary app", f["app_endpoints"])):
        assert e["refused"] and "not permitted" in e["detail"] \
            and not e["detail"].startswith("Denied"), (
            f"{who}'s nodes.resolve_endpoints on the unclaimed node: "
            f"{e['detail']} — want the op's not permitted")

    a = f["app_claim"]
    assert a["refused"] and "not permitted" in a["detail"], (
        f"an ordinary app's user.bootstrap: {a['detail']}")

    assert f["claim"]["user"] and f["claim"]["token"], f"the manager's claim: {f['claim']}"

    # why the manager: it holds mod.apphost.manage_token_action on its own
    # node by appointment, for a query that originates on the node (mod/sys
    # authorizers). An app holds it by nothing, and the gate of a claimed node
    # admits every op, so the op itself refuses the app.
    lt = f["manager_list_tokens"]
    assert not lt["refused"], f"the manager's apphost.list_tokens on the claimed node: {lt['detail']}"
    ct = f["manager_create_token"]
    assert not ct["refused"] and ct.get("identity") == f["claim"]["user"], (
        f"the manager's apphost.create_token for the user: {ct['detail']}, "
        f"{ct.get('identity')}; want a token of {f['claim']['user']}")
    at = f["app_create_token"]
    assert at["refused"] and "not permitted" in at["detail"] \
        and not at["detail"].startswith("Denied"), (
        f"an ordinary app's apphost.create_token on the claimed node: {at['detail']} "
        "— want the op's not permitted")

    print(f"oracle: one manager {manager[:8]}… appointed; fresh → unclaimed → claimed; "
          "the manager served before the claim, and neither it nor an ordinary "
          "app was permitted to resolve the node's endpoints; later appointments refused; "
          "an ordinary app could not claim; after the claim the manager listed the "
          "tokens and minted the user's, and an ordinary app was not permitted to")


main()
