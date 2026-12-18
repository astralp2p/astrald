#!/usr/bin/env python3
"""Oracle: a node claimed with the User's words enters the swarm when the User introduces it.

`first`, the node that generated the words, is stopped (introduce-node-setup).
Right after its claim `replacement` lists itself alone and no member lists it,
though the same User claimed it: its membership is one no peer holds. A
user.info across the link is refused both ways, since SeeSwarm admits a member
of the swarm asked and neither node is a member of the other's.

Then the User asks user.introduce of `member` on `replacement`. The ack comes,
and the sync that follows leaves `member`, `sibling` and `replacement` each
listing the same four nodes: themselves, the others and `first`, `first`
unlinked, never the expelled `banned`, whose ban each holds. `member` and
`replacement` hold each other's membership as an entry of their own sets, and
no node logged a contract it was pushed. The introductions of `replacement`
itself, of the User, of the expelled `banned`, and of `sibling` over the link
are refused, each with its own text.

The restored node needs no join: its claim is its membership. Its own join,
carried through user.carry_join and answered with the User's key, is refused;
TestRestoredFromWordsNodeIsRefusedASecondMembership (mod/user/src) proves that
in process, since no op lets a claimed node carry its own join.
"""
import asyncio

import astral

from lib import joinreq
from lib.sessionio import load

PAIR = ("member", "sibling")
TAPPED = ("member", "sibling", "replacement")
# What each introduction the driver asked for must be refused with: the
# ErrIntroduceSelf and ErrExpelled of astral-go's api/user, and the origin
# refusal that precedes every other check of the op
# (mod/user/src/op_introduce.go).
REFUSED = {
    "self": "cannot introduce to self",
    "user": "cannot introduce to self",
    "expelled": "identity expelled from swarm",
    "network": "origin not allowed: network",
}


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


async def holds(node: dict, subject: dict, issuer: str) -> int:
    """How many memberships of `subject` that `issuer` issued the SwarmState
    of `node` holds."""
    async with await astral.connect(node["endpoint"], token=node["token"]) as c:
        return len(await joinreq.memberships(c, subject["identity"], issuer))


def gaps(views: dict, nodes: dict, first: str) -> list:
    """Every way the views differ from a swarm that took `replacement` in."""
    ids = {k: nodes[k]["identity"] for k in (*PAIR, "replacement", "banned")}
    names = {i: k for k, i in ids.items()} | {first: "first"}
    want = {ids[k] for k in (*PAIR, "replacement")} | {first}
    out = []
    for k, v in views.items():
        missing = sorted(names[i] for i in want - v["roster"])
        extra = sorted(names.get(i, i) for i in v["roster"] - want)
        if missing or extra:
            out.append(f"{k} does not list {missing} and lists {extra} besides")
        if first in v["linked"]:
            out.append(f"{k} lists the stopped first linked")
        if ids["banned"] not in v["bans"]:
            out.append(f"{k} does not hold the ban of banned")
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


def check_cross_info(f: dict) -> None:
    """user.info across the link, from each node of the other, is refused."""
    for key in ("replacement_of_member", "member_of_replacement"):
        i = f["cross_info"][key]
        assert not i["answered"], f"user.info across the link ({key}) answered {i}; want not permitted"
        assert "not permitted" in i["detail"], (
            f"user.info across the link ({key}) was refused as {i['detail']!r}; want not permitted")


def check_introduced(f: dict) -> None:
    """The control of the refusals: the User's introduction of member went through."""
    i = f["introduce"]
    assert not i["refused"], f"user.introduce of member as the User on replacement was refused: {i['detail']}"
    assert f["synced"], ("member, sibling and replacement did not list the same four nodes, "
                         "or replacement did not hold the ban of banned, within the driver's window")


def check_refusals(f: dict) -> None:
    """Each introduction that must fail was refused, with the text of its own guard."""
    assert set(f["refusals"]) == set(REFUSED), (
        f"the driver asked for {sorted(f['refusals'])}, want {sorted(REFUSED)}")
    for k, want in REFUSED.items():
        r = f["refusals"][k]
        assert r["refused"], f"user.introduce ({k}) was acked; want {want!r}"
        assert want in r["detail"], f"user.introduce ({k}) was refused as {r['detail']!r}; want {want!r}"


def check_no_push(f: dict) -> None:
    """No node logged a pushed contract, and every tap saw its node's log."""
    assert set(f["taps"]) == set(TAPPED), f"the driver tapped {sorted(f['taps'])}, want {sorted(TAPPED)}"
    for k, tap in f["taps"].items():
        assert tap["refused"] is None and tap["broken"] is None and tap["entries"] > 0, (
            f"the log tap of {k} is incomplete: {tap}")
        assert not f["pushed"][k], f"{k} logged a pushed contract: {f['pushed'][k]}"


async def check_sets(nodes: dict, user: str, first: str) -> None:
    """member and replacement hold each other's membership as an entry of their own set.

    why first issues member's: first held the manager role from user.bootstrap
    and member joined through it for no power (introduce-node-setup), so the
    carrier node proposed and signed the membership itself (proposeJoin,
    mod/user/src/join_filing.go). replacement's is its claim, the User's.
    """
    member, replacement = nodes["member"], nodes["replacement"]
    assert await holds(member, replacement, user), "the SwarmState of member holds no membership of replacement"
    assert await holds(replacement, member, first), "the SwarmState of replacement holds no membership of member"


async def main():
    doc = load()
    nodes, facts = doc["nodes"], doc["facts"]
    f, swarm = facts["introduce_node"], facts["introduce_swarm"]

    check_claim(f, swarm["user"], nodes)
    check_cross_info(f)
    check_introduced(f)
    check_refusals(f)
    check_no_push(f)
    views = {k: await view(nodes[k]) for k in TAPPED}
    left = gaps(views, nodes, swarm["first"])
    assert not left, "the swarm did not take replacement in as the introduction should: " + "; ".join(left)
    await check_sets(nodes, swarm["user"], swarm["first"])

    print("oracle: replacement started alone and user.info across the link was refused; the "
          "User's user.introduce of member took it in, member, sibling and replacement list the "
          "same four nodes and hold the ban, no contract was pushed, and the introduction of "
          "itself, of the User, of the expelled banned and over the link was refused")


asyncio.run(main())
