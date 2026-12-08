#!/usr/bin/env python3
"""Oracle: a type nobody shipped crosses the link, and only once its schema does.

The oracle is a fresh process, so its blueprint registry starts empty — it has
never heard of the driver's type. That makes the negative a control it performs
on itself rather than a claim it inherits: read the object first and fail, pull
the schema from the node that holds it, read it again and succeed. One
process, one reading connection, one difference.

The object is read through node1, as node1, from node2, and node1 is never
taught the type. Its registry is checked before and after and does not hold
the type either time: nothing replicates a blueprint between nodes, and
nothing needs to — node1 forwards the query and carries the answer back as
opaque bytes, decoding neither. What has to learn the schema is whoever
decodes, and here that is this process. It pulls the schema from node2, the
node that holds it, through a direct User session there.

why node1 reads as itself: node1 holds the claim, a Privileged membership,
and node2 shows its objects to Trusted and Privileged siblings.
why the schema is pulled through a direct session: objects.get_blueprint asks
mod.auth.use_blueprints_action, which only the User and the node itself hold,
and no node relays with the User as caller (astrald, the tier matrix).
"""
import asyncio

import astral
from astral.errors import BlueprintNotFound

from lib.sessionio import load

# The schema the driver registered, as this oracle expects to find it.
WANT_FIELDS = (("Label", "string16"), ("Serial", "uint64"))


async def main():
    doc = load()
    n1, n2 = doc["nodes"]["node1"], doc["nodes"]["node2"]
    facts = doc["facts"]
    type_name = facts["probe_type"]
    object_id = facts["probe_object_id"]

    # why the type check first: the fact is the node's answer as text, and an
    # operator that wrote a yes/no instead kept no answer to judge.
    answer = facts["reregister_answer"]
    assert isinstance(answer, str), (
        f"reregister_answer is {answer!r}, not the text the node answered to "
        f"registering {type_name} twice")
    assert "already registered" in answer, (
        f"registering {type_name} twice answered {answer!r} — a registry that "
        "takes the second definition lets any caller redefine a live type's "
        "wire shape")

    # why node2 mints the User token: `user_token` authenticates on node1 only.
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c2:
        user_on_node2 = (await c2.apphost.create_token(facts["user_id"])).token

    async with await astral.connect(n1["endpoint"], token=n1["token"]) as c1, \
            await astral.connect(n2["endpoint"], token=user_on_node2) as u2:
        before = await c1.objects.blueprints()
        assert type_name not in before, (
            f"node1 knows {type_name} before anything was pulled — the schema "
            "reached it by some route this test does not model")

        # 1. No schema, no reading. This is the negative, and it is this
        #    process's own state that makes it true.
        # why BlueprintNotFound alone: StreamCorrupted is also what a
        # genuinely truncated frame raises, so catching it here would swallow a
        # real framing fault as the expected negative.
        try:
            got = await c1.objects.load(object_id, target=n2["identity"])
        except BlueprintNotFound as e:
            assert type_name in str(e), (
                f"the decode failed with {e!r}, which does not name "
                f"{type_name} — that is a different failure wearing the same "
                "exception")
        else:
            raise AssertionError(
                f"decoded {object_id[:16]}… as {got!r} without ever holding a "
                f"schema for {type_name} — the blueprint is not what makes the "
                "type readable")

        # 2. Pull the schema from node2, which holds it.
        learned = await u2.objects.learn(type_name)
        shape = tuple((f.name, getattr(f.spec, "primitive_type", ""))
                      for f in learned.fields)
        assert shape == WANT_FIELDS, (
            f"the schema pulled for {type_name} is {shape}, not {WANT_FIELDS}")

        # 3. The same read across the link, now that the schema is here.
        decoded = await c1.objects.load(object_id, target=n2["identity"])

        after = await c1.objects.blueprints()

    assert decoded.ASTRAL_TYPE == type_name, (
        f"{object_id[:16]}… decoded as {decoded.ASTRAL_TYPE}, not {type_name}")
    assert decoded.get("Label") == facts["probe_label"], (
        f"Label decoded as {decoded.get('Label')!r}, not "
        f"{facts['probe_label']!r}")
    assert int(decoded.get("Serial")) == facts["probe_serial"], (
        f"Serial decoded as {decoded.get('Serial')!r}, not "
        f"{facts['probe_serial']}")

    assert type_name not in after, (
        f"node1 learned {type_name} in the course of relaying it — the object "
        "crossed, so the node in the middle was supposed to stay ignorant")

    print(f"oracle: {type_name} was unreadable here, pulled from node2, and "
          f"then decoded {object_id[:16]}… across the link as "
          f"{facts['probe_label']!r}/{facts['probe_serial']} — node1 never "
          "held the type")


asyncio.run(main())
