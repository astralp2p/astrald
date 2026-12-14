#!/usr/bin/env python3
"""Oracle: an expelled ManageSwarm node is refused every swarm call on node1,
and node1's roster and bans stay as the expulsion left them.

Judged from the driver's record and the oracle's own reads:

- emn1 holds three contracts from the User to emn2, the claim emn2 made from
  the User's words: a Membership, a ManageSwarmAction and a
  ManageUserDataAction contract, one permit each;
- emn1's own node token, the node the User claimed, was refused the answer of
  emn3's join with "no power", and emn3 stayed out of emn1's roster: a node's
  own token signs no membership, though its claim gave it ManageSwarmAction,
  since the holder clauses leave this node out;
- the baseline, read before any call: emn1's roster is emn1, emn2 and emn3,
  and it holds no ban;
- the controls, made with a token for emn2's identity while emn2 was a member:
  `user.list_expelled` and `user.list_siblings` answered, which shows the
  token acts as a member, so the refusals of the reads below are the ban's
  doing; `user.expel` naming the User read "cannot expel the swarm user":
  AdminSwarm admits a ManageSwarmAction holder (c9_addnodes), and `Expel`
  refuses the User as its subject;
- after the User expelled emn2: emn1's roster is emn1 and emn3, and its one
  ban names emn2;
- the four calls made then, with the same token, are each refused "not
  permitted", and emn1's roster and bans read after each equal that state:
  the expelled node expelled no one;
- the oracle repeats the three reads and the expel itself with a token of its
  own, has emn1's node token try to expel emn3 and reads "not permitted", and
  checks that emn3 was not banned.
"""
import asyncio

import astral

from lib.claim import MEMBER
from lib.sessionio import load

CALLS = ("list_expelled", "list_siblings", "expel_user")
DENIED = "not permitted"
# mod/user errors.go ErrExpelSwarmUser: Expel refuses the User as its subject,
# after AdminSwarm admitted the caller
SWARM_USER = "cannot expel the swarm user"
# mod/user errors.go ErrNoPower: AnswerAs refuses an answer auth does not allow
NO_POWER = "no power"
# why one permit each: a Membership carries exactly the member permit
# (api/user/membership.go), and a management contract one management permit
# (api/user/management.go).
CLAIM = sorted([[MEMBER], ["mod.user.manage_swarm_action"], ["mod.user.manage_user_data_action"]])


async def refusal(coro) -> str:
    try:
        v = await asyncio.wait_for(coro, 20)
    except Exception as e:  # noqa: BLE001 — the refusal text is what is judged
        return str(e)
    raise AssertionError(f"answered, not refused: {v!r}")


async def main():
    doc = load()
    n1 = doc["nodes"]["emn1"]
    f = doc["facts"]
    id1, id2, id3 = (doc["nodes"][n]["identity"] for n in ("emn1", "emn2", "emn3"))
    user_id = f["user_id"]
    assert (f["banned_id"], f["member_id"]) == (id2, id3)

    # --- the record: node token, baseline, controls, expulsion, refusals -
    assert f["holder_permits"] == CLAIM, (
        f"emn1 holds contracts of emn2 with the permits {f['holder_permits']}, "
        f"not the claim {CLAIM}")

    na = f["node_answer"]
    assert na["outcome"] == "refused" and NO_POWER in na["detail"], (
        f"emn1's node token answering emn3's join: {na['outcome']}: {na['detail']}; "
        f"wanted {NO_POWER!r}, since the holder clauses leave this node out")
    assert id3 not in na["after"]["roster"] and na["after"]["bans"] == [], (
        f"emn1 reads {na['after']} after its node token's answer; emn3 joined")

    base = f["baseline"]
    assert set(base["roster"]) == {id1, id2, id3} and base["bans"] == [], (
        f"baseline: roster {base['roster']}, bans {base['bans']}; wanted emn1, "
        "emn2 and emn3 with no ban")

    ctl = f["controls"]
    assert set(ctl) == set(CALLS), f"controls recorded: {sorted(ctl)}"
    for name in ("list_expelled", "list_siblings"):
        assert ctl[name]["outcome"] == "answered", (
            f"control {name}: {ctl[name]['outcome']}: {ctl[name]['detail']}; emn2 "
            "was a member and should have been answered")
    assert ctl["expel_user"]["outcome"] == "refused" and SWARM_USER in ctl["expel_user"]["detail"], (
        f"control expel_user: {ctl['expel_user']['outcome']}: {ctl['expel_user']['detail']!r}; "
        f"wanted {SWARM_USER!r}, since AdminSwarm admits a ManageSwarmAction holder")

    settled = f["expelled"]
    assert set(settled["roster"]) == {id1, id3} and settled["bans"] == [id2], (
        f"after the expulsion: roster {settled['roster']}, bans {settled['bans']}; "
        "wanted emn1 and emn3, and a ban on emn2")

    refusals = f["refusals"]
    assert set(refusals) == set(CALLS) | {"expel_member"}, (
        f"refusals recorded: {sorted(refusals)}")
    for name, r in refusals.items():
        assert r["outcome"] == "refused", (
            f"{name}: {r['outcome']}: {r['detail']}; the expelled node was answered")
        assert DENIED in r["detail"], (
            f"{name}: refused with {r['detail']!r}, not {DENIED!r}")
        assert r["after"] == settled, (
            f"{name}: emn1 reads {r['after']} after the call, not {settled}")

    # --- the oracle's own calls, as emn2's identity ----------------------
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        token = (await c.apphost.create_token(id2)).token
    async with await astral.connect(n1["endpoint"], token=token) as m:
        for label, coro in (("user.list_expelled", m.user.list_expelled()),
                            ("user.list_siblings", m.user.list_siblings()),
                            ("user.expel(emn3)", m.user.expel(id3))):
            text = await refusal(coro)
            assert DENIED in text, f"{label} as the expelled node: {text!r}"
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        text = await refusal(c.user.expel(id3))
    assert DENIED in text, f"user.expel(emn3) with emn1's node token: {text!r}"

    # --- emn1's state, read as the User ----------------------------------
    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c:
        user_token = (await c.apphost.create_token(user_id)).token
    async with await astral.connect(n1["endpoint"], token=user_token) as u:
        roster = {str(m.identity) for m in await u.user.swarm_status()}
        bans = [str(e.expulsion.subject) for e in await u.user.list_expelled()]
    assert roster == {id1, id3}, f"emn1's roster is {sorted(roster)}, not emn1 and emn3"
    assert bans == [id2], f"emn1 holds bans on {bans}, not on emn2 alone"

    print("oracle: emn1's node token was refused the join's answer and expel; "
          f"the expelled ManageSwarm node read each swarm call as {DENIED!r} on "
          "emn1 after its reads were answered before the ban; emn1's roster and "
          "bans stayed as the expulsion left them")


asyncio.run(main())
