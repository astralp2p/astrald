#!/usr/bin/env python3
"""Driver: who reads and who writes which VFS of the swarm, by the role the
caller holds.

The driver acts and judges nothing. It registers three apps, two on node1
(`app1`, `app2`) and one on node2 (`app3`). The User looks at app1's VFS, then
each owner writes a file into its own, its first use of it. Then every asker
makes its calls and the driver records how each came back, under the name
`<asker>.<op>.<target>`:

- an app on node1 reads and stats the files of eight entries of node1's VFS
  `swarmstate` that name app1 or app2 or neither (below), reads each of the eight
  with `user.read_swarm_state_entry` (the op `entry` of the label), and lists,
  reads and stats its own VFS and the other app's;
- the User on node1, and node1's own token, read and write app1's VFS;
- node1, the swarm's manager, reads and writes app3's VFS on node2 over the
  link, and node2, a Member, tries the same on app1's VFS on node1;
- the User on node2, by a token node2 mints, reads app3's VFS.

why both: only a contract lets an app read a file of `swarmstate`, and neither app
holds one, while the op answers an app each entry it sees.
why these entries: an app sees the app requests whose FiledBy or Subject is it,
the answer that names such a request and the contracts it is party to
(mod/apphost/src/authorizers.go, `seesAppEntry`). app1 raises a request about
itself, app2 one about itself, and app1 one about app2, which concerns both;
the User answers the first two. So app1 sees its hosting contract, its request,
the answer to it and the request about app2; app2 sees the mirror of the first
three and the request about app2; neither sees the other's, or the membership of
node2, which concerns no app.
why a request raised and not a registration request: the registration request
of an app is filed by the host before the app exists and names the host, so it
concerns no app.
why a write that must fail names a path of its own: the oracle looks for it in
the VFS afterwards, so a write that a gate let through shows there whatever the
driver read back.
why the User looks first: a registration creates no VFS and the User's call
creates none for an app, so `no such vfs` there shows that app1's own write made
its VFS (astral-docs vfs README, Creation).
"""
import asyncio

import astral

from lib import jsonops, swarmstate, vfsops
from lib.sessionio import load, write_facts

CONTRACT = "mod.auth.signed_contract"
APPROVAL = "mod.user.signed_approval"
NOTES = {"app1": b"notes of app1", "app2": b"notes of app2", "app3": b"notes of app3"}
PLANTED = {"app1": "/notes/app1.txt", "app2": "/notes/app2.txt", "app3": "/notes/app3.txt"}


REQUEST_KIND = "mod.apphost.signed_app_request"


async def raise_request(c, subject: str, intent: str) -> str:
    """The entry ID of the app request the caller `c`, an app, raised about
    `subject`.

    why a raw query: astral-py binds no `apphost.raise_app_request`.
    """
    return str(await jsonops.value(
        c, f"apphost.raise_app_request?subject={subject}&intent={intent}&out=json"))


async def answered(u, request: str) -> str:
    """The User approves the app request `request`; the entry ID of the
    approval, read from the entries as the User holds them."""
    await jsonops.value(u, f"user.answer_request?id={request}&answer=approve&as=user&out=json")
    (found,) = [i for i, d in (await swarmstate.entries(u)).items()
                if d["Type"] == APPROVAL and d["Object"]["Approval"]["RequestID"] == request]
    return found


async def hosting_contract(u, app: str, host: str) -> str:
    """The entry ID of the contract `host` issued to the app `app`."""
    (found,) = [i for i, d in (await swarmstate.entries(u)).items()
                if d["Type"] == CONTRACT and d["Object"]["Contract"]["Subject"] == app
                and d["Object"]["Contract"]["Issuer"] == host]
    return found


async def asks(c, vfs: str, op: str, path: str, **kw) -> dict:
    if op == "write":
        return await vfsops.write(c, vfs, path, b"written by a caller that holds no right to", **kw)
    return await getattr(vfsops, op)(c, vfs, path, **kw)


async def main():
    doc = load()
    nodes, facts = doc["nodes"], doc["facts"]
    n1, n2 = nodes["node1"], nodes["node2"]
    user, user_token = facts["user_id"], facts["user_token"]
    matrix: dict = {}

    async def record(asker: str, c, vfs: str, op: str, path: str, label: str, **kw):
        matrix[f"{asker}.{op}.{label}"] = await asks(c, vfs, op, path, **kw)

    async with await astral.connect(n1["endpoint"], token=n1["token"]) as node1, \
            await astral.connect(n2["endpoint"], token=n2["token"]) as node2:
        reg = {"app1": await node1.apphost.register(name="vfs-role-app1"),
               "app2": await node1.apphost.register(name="vfs-role-app2"),
               "app3": await node2.apphost.register(name="vfs-role-app3")}
        ids = {k: str(a.identity) for k, a in reg.items()}

        async def app(name: str):
            home = n2 if name == "app3" else n1
            return await astral.connect(home["endpoint"], token=reg[name].token)

        async with await astral.connect(n1["endpoint"], token=user_token) as c:
            before_first_use = await vfsops.ls(c, ids["app1"], "/")

        # each owner writes a file into its own VFS: the owner's own write
        for name, data in NOTES.items():
            async with await app(name) as c:
                matrix[f"{name}.write.own"] = await vfsops.write(c, None, PLANTED[name], data)

        async with await app("app1") as a1, await app("app2") as a2, \
                await astral.connect(n1["endpoint"], token=user_token) as u1:
            r1 = await raise_request(a1, ids["app1"], "own")
            r2 = await raise_request(a2, ids["app2"], "own")
            r12 = await raise_request(a1, ids["app2"], "about-app2")
            held = await swarmstate.entries(u1)
            (membership,) = [i for i, d in held.items()
                             if d["Type"] == CONTRACT
                             and d["Object"]["Contract"]["Subject"] == n2["identity"]
                             and d["Object"]["Contract"]["Issuer"] == n1["identity"]]
            named = {
                "membership": (CONTRACT, membership),
                "app1_contract": (CONTRACT, await hosting_contract(u1, ids["app1"], n1["identity"])),
                "app1_request": (REQUEST_KIND, r1),
                "app1_answer": (APPROVAL, await answered(u1, r1)),
                "app2_contract": (CONTRACT, await hosting_contract(u1, ids["app2"], n1["identity"])),
                "app2_request": (REQUEST_KIND, r2),
                "app2_answer": (APPROVAL, await answered(u1, r2)),
                "request_about_app2": (REQUEST_KIND, r12),
            }
            held = await swarmstate.entries(u1)

        # an app on node1 asks for the entries of SwarmState and the VFSes of apps
        for asker in ("app1", "app2"):
            other = "app2" if asker == "app1" else "app1"
            async with await app(asker) as c:
                await record(asker, c, n1["identity"], "ls", "/", "swarmstate",
                             name=swarmstate.VFS)
                for label, (kind, id_) in named.items():
                    path = f"/{kind}/{id_}"
                    for op in ("read", "stat"):
                        await record(asker, c, n1["identity"], op, path, label,
                                     name=swarmstate.VFS)
                    matrix[f"{asker}.entry.{label}"] = await swarmstate.read_entry(c, id_)
                await record(asker, c, ids[asker], "ls", "/notes", "own")
                await record(asker, c, ids[asker], "read", PLANTED[asker], "own")
                await record(asker, c, ids[asker], "stat", PLANTED[asker], "own")
                await record(asker, c, ids[other], "ls", "/notes", "other")
                await record(asker, c, ids[other], "read", PLANTED[other], "other")
                await record(asker, c, ids[other], "stat", PLANTED[other], "other")
                await record(asker, c, ids[other], "write", f"/notes/{asker}-was-here", "other")
                await record(asker, c, n1["identity"], "write", f"/{asker}-was-here", "node1")
                await record(asker, c, n1["identity"], "ls", "/", "node1")

        # the User and node1's own token read every VFS of node1, and write it
        async with await astral.connect(n1["endpoint"], token=user_token) as c:
            await record("user", c, ids["app1"], "ls", "/notes", "app1")
            await record("user", c, ids["app1"], "read", PLANTED["app1"], "app1")
            await record("user", c, ids["app2"], "read", PLANTED["app2"], "app2")
            await record("user", c, n1["identity"], "ls", "/", "node1")
            for label, (kind, id_) in named.items():
                await record("user", c, n1["identity"], "read", f"/{kind}/{id_}", label,
                             name=swarmstate.VFS)
            await record("user", c, ids["app1"], "write", "/notes/by-user.txt", "app1")
        await record("node1", node1, ids["app1"], "read", PLANTED["app1"], "app1")
        await record("node1", node1, ids["app1"], "write", "/notes/by-node.txt", "app1")

        # node1 is the swarm's manager: over the link it reads node2's app VFS and writes none
        for op, path in (("ls", "/notes"), ("read", PLANTED["app3"]), ("stat", PLANTED["app3"]),
                         ("write", "/node1-was-here")):
            await record("manager", node1, ids["app3"], op, path, "app3", target=n2["identity"])
        # node2 is a Member: over the link it reads and writes no app's VFS of node1
        for op, path in (("ls", "/notes"), ("read", PLANTED["app1"]), ("stat", PLANTED["app1"]),
                         ("write", "/node2-was-here")):
            await record("member", node2, ids["app1"], op, path, "app1", target=n1["identity"])

        # the User on node2, by a token node2 mints, reads app3's VFS
        minted = str((await node2.apphost.create_token(user)).token)
        async with await astral.connect(n2["endpoint"], token=minted) as c:
            await record("user2", c, ids["app3"], "ls", "/notes", "app3")
            await record("user2", c, ids["app3"], "read", PLANTED["app3"], "app3")

    write_facts({"entries": {k: {"kind": v[0], "id": v[1], "doc": held[v[1]]}
                             for k, v in named.items()},
                 "apps": ids,
                 "files": {k: {"path": PLANTED[k], "data": NOTES[k].decode()} for k in NOTES},
                 "before_first_use": before_first_use,
                 "matrix": matrix})
    allowed = sorted(k for k, r in matrix.items() if r["outcome"] == "allowed")
    print(f"driver: {len(matrix)} calls, {len(allowed)} allowed")


asyncio.run(main())
