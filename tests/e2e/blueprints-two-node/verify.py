#!/usr/bin/env python3
"""Oracle: a type nobody shipped crosses the link, and only once its schema is
learned.

The oracle is a fresh process, so its blueprint registry starts empty — it has
never heard of the driver's type. That makes the negative a control it performs
on itself rather than a claim it inherits: read the object first and fail, learn
the schema from node1, read it again and succeed. One process, one
difference.

The object is read through node2 by an app of node2 that holds the object reads
through the chain node1 → node2 → app (lib/clauses.py `object_reader`), and
node2 is never taught the type. Its registry is checked before and after and
does not hold the type either time: nothing replicates a blueprint between
nodes, and nothing needs to — node2 forwards the query and carries the answer
back as opaque bytes, decoding neither. What has to learn the schema is whoever
decodes, and here that is this process. It learns the schema from node1, as the
User there: mod.objects.read_blueprint_action admits the User, the node itself
and an app it hosts, and node2 is a Member, so no query over the link reads a
blueprint on node1.
"""
import asyncio

import astral
from astral.errors import BlueprintNotFound

from lib import clauses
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

    # why an app of node2 for the read: node2, a Member, reads no object of
    # node1 as itself (objects.load asks mod.objects.read_object_action, which
    # no Member holds), and its app reads through the chain node1 → node2 → app.
    # why the User on node1 for the schema: node2, a Member, reads no
    # blueprint on node1 as itself (objects.get_blueprint asks
    # mod.objects.read_blueprint_action, which no sibling holds), and
    # relaying as the User ends for every member.
    reader = await clauses.object_reader(n2, n1, facts["user_token"],
                                         "blueprints-two-node-reader")
    async with await astral.connect(n2["endpoint"], token=n2["token"]) as c2, \
            await astral.connect(n2["endpoint"], token=reader) as app, \
            await astral.connect(n1["endpoint"],
                                 token=facts["user_token"]) as c1:
        before = await c2.objects.blueprints()
        assert type_name not in before, (
            f"node2 knows {type_name} before anything was pulled — the schema "
            "reached it by some route this test does not model")

        # 1. No schema, no reading. This is the negative, and it is this
        #    process's own state that makes it true.
        # why BlueprintNotFound alone: StreamCorrupted is also what a
        # genuinely truncated frame raises, so catching it here would swallow a
        # real framing fault as the expected negative.
        try:
            got = await app.objects.load(object_id, target=n1["identity"])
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

        # 2. Learn the schema from node1. node2 has no idea what this type is;
        #    node1 does, and the User asks it there.
        learned = await c1.objects.learn(type_name)
        shape = tuple((f.name, getattr(f.spec, "primitive_type", ""))
                      for f in learned.fields)
        assert shape == WANT_FIELDS, (
            f"the schema pulled for {type_name} is {shape}, not {WANT_FIELDS}")

        # 3. The same read, now that the schema is here.
        decoded = await app.objects.load(object_id, target=n1["identity"])

        after = await c2.objects.blueprints()

    assert decoded.ASTRAL_TYPE == type_name, (
        f"{object_id[:16]}… decoded as {decoded.ASTRAL_TYPE}, not {type_name}")
    assert decoded.get("Label") == facts["probe_label"], (
        f"Label decoded as {decoded.get('Label')!r}, not "
        f"{facts['probe_label']!r}")
    assert int(decoded.get("Serial")) == facts["probe_serial"], (
        f"Serial decoded as {decoded.get('Serial')!r}, not "
        f"{facts['probe_serial']}")

    assert type_name not in after, (
        f"node2 learned {type_name} in the course of relaying it — the object "
        "crossed, so the node in the middle was supposed to stay ignorant")

    print(f"oracle: {type_name} was unreadable here, learned from node1, and "
          f"then decoded {object_id[:16]}… through node2 as "
          f"{facts['probe_label']!r}/{facts['probe_serial']} — node2 never "
          "held the type")


asyncio.run(main())
