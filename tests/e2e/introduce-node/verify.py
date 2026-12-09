#!/usr/bin/env python3
"""Oracle: a node claimed with the User's words is not taken into the swarm by any push.

`first`, the node that generated the words, is stopped (introduce-node-setup).
Right after its claim `replacement` lists itself alone and no member lists it,
though the same User claimed it: its membership is one no peer holds. The node
has no user.introduce, and after the driver's hold `member` and `sibling` still
list each other and `first`, `first` unlinked, hold the ban of `banned`, and
list nothing of `replacement`, which lists itself alone. A user.info across the
link is refused both ways, since SeeSwarm admits a member of the swarm asked
and neither node is a member of the other's.

The node joins again through user.carry_join with itself as the joiner and the
User's key answering; that recovery is proved in process by
TestRestoredFromWordsNodeJoinsAndAnswersItsOwnRequest (mod/user/src), since no
op lets a claimed node carry its own join.
"""
import asyncio

import astral

from lib.sessionio import load

PAIR = ("member", "sibling")


async def view(node: dict) -> dict:
    """The swarm as node lists it: the identities, the linked ones, and the
    bans it holds."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        listed = [m for m in await c.user.swarm_status() if m.identity is not None]
        roster = {str(m.identity) for m in listed}
        linked = {str(m.identity) for m in listed if m.linked}
        bans = {str(e.expulsion.subject) for e in await c.user.list_expelled()
                if e.expulsion is not None and e.expulsion.subject is not None}
    return {"roster": roster, "linked": linked, "bans": bans}


def gaps(views: dict, nodes: dict, first: str) -> list:
    """Every way the views differ from a swarm that left `replacement` out."""
    ids = {k: nodes[k]["identity"] for k in (*PAIR, "replacement", "banned")}
    out = []
    for k in PAIR:
        v = views[k]
        missing = [name for name in PAIR if ids[name] not in v["roster"]]
        if missing:
            out.append(f"{k} does not list {missing}")
        if first not in v["roster"]:
            out.append(f"{k} does not list the stopped first")
        elif first in v["linked"]:
            out.append(f"{k} lists the stopped first linked")
        if ids["replacement"] in v["roster"]:
            out.append(f"{k} lists replacement, which no peer holds a membership of")
        if ids["banned"] in v["roster"]:
            out.append(f"{k} lists the expelled banned")
        if ids["banned"] not in v["bans"]:
            out.append(f"{k} does not hold the ban of banned")
    if views["replacement"]["roster"] != {ids["replacement"]}:
        out.append(f"replacement lists {sorted(views['replacement']['roster'])}; want itself alone")
    return out


def check_claim(f: dict, user: str, nodes: dict) -> None:
    r = nodes["replacement"]["identity"]
    assert "first" not in nodes, "the session view names first, which the world stopped"
    assert f["replacement_user"] == user, (
        f"replacement was claimed for {f['replacement_user']}, not the User {user}")
    for k in PAIR:
        assert r not in f["before"][k], f"{k} listed replacement right after its claim"
    assert f["before"]["replacement"] == [r], (
        f"replacement listed {f['before']['replacement']} right after its claim; want itself alone")


def check_introduce_gone(f: dict) -> None:
    i = f["introduce"]
    assert i["refused"], f"user.introduce as the User answered {i}; the node has no such op"


def check_cross_info(f: dict) -> None:
    """user.info across the link, from each node of the other, is refused."""
    for key in ("replacement_of_member", "member_of_replacement"):
        i = f["cross_info"][key]
        assert not i["answered"], f"user.info across the link ({key}) answered {i}; want not permitted"
        assert "not permitted" in i["detail"], (
            f"user.info across the link ({key}) was refused as {i['detail']!r}; want not permitted")


async def main():
    doc = load()
    nodes, facts = doc["nodes"], doc["facts"]
    f, swarm = facts["introduce_node"], facts["introduce_swarm"]

    check_claim(f, swarm["user"], nodes)
    check_introduce_gone(f)
    check_cross_info(f)
    views = {k: await view(nodes[k]) for k in (*PAIR, "replacement")}
    left = gaps(views, nodes, swarm["first"])
    assert not left, "the swarm took replacement in, or lost a member: " + "; ".join(left)

    print("oracle: with first stopped, replacement started alone and stayed alone; "
          "member and sibling list nothing of it, hold the ban and list each other, "
          "the node has no user.introduce, and user.info across the link is "
          "refused both ways")


asyncio.run(main())
