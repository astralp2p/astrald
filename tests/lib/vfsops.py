"""How a test calls the VFS ops of a node and reads whether the node allowed
them (mod/vfs/src).

`vfs` is the identity that holds the VFS and `name` the VFS's name; a call
without `name` acts on the VFS named `default`.

Each call returns one outcome dict, never raises on a refusal, so a driver can
record it and an oracle judge it:

- `{"outcome": "allowed", ...}` plus what the op answered;
- `{"outcome": "refused", "detail": "not permitted"}` for the op's own
  `error_message` reading `not permitted`;
- `{"outcome": "rejected", "detail": ...}` for a query the node rejected with
  code 1, which is how `vfs.read` refuses (it answers raw bytes and has no
  `error_message`), and how a node refuses a relayed caller before an op runs;
- `{"outcome": "reset", "detail": ...}` for a write whose refusal was lost, below;
- `{"outcome": "error", "detail": ...}` for any other failure, among them the
  `error_message`s `not found`, `no such vfs` and `not a folder`, which an
  authorized caller reads.

why `rejected` is not `refused` for a read: a rejection carries no reason, and
a path that does not exist rejects as well. A test that needs the reason asks
`stat` of the same path, which answers `not permitted` before it looks the
path up.

why a write can read `reset`: it sends its body at once, and a node that refuses
before it reads the body answers `not permitted` and closes, so the body already
sent can make the stream end under the caller, as `ConnectionResetError` or a
`ProtocolError` (swarm-authz-matrix meets the same race). A test judges a write
that reads `reset` by the state, never by its text.

why a raw query: astral-py binds no `vfs` module. A caller on another node
passes `target=` as it does to any op, and a body-less op takes no `in=`.

why `in=text` for a write: a `blob` is an untyped object, so the JSON form
cannot carry it; the text form is `#[]:` and its Base64 payload, then the
`mod.objects.commit_msg` that commits it (astral-docs vfs.write).
"""
import asyncio
import base64
import json
from urllib.parse import urlencode

from astral.errors import AstralError, ProtocolError, QueryRejected
from astral.objectid import object_id_of_bytes

from lib import jsonops

# why a deadline: a query nobody routes hangs rather than answering, and a
# refusal that waits on an evaluator takes up to its 250 ms question.
DEADLINE = 15

NOT_PERMITTED = "not permitted"


def _qs(op: str, vfs: str | None, path: str | None, name: str | None, **more) -> str:
    args = {"vfs": vfs, "name": name, "path": path, **more}
    args = {k: v for k, v in args.items() if v is not None}
    return op + ("?" + urlencode(args) if args else "")


def _failed(e: Exception) -> dict:
    detail = f"{type(e).__name__}: {e}"[:300]
    if isinstance(e, QueryRejected) and e.code == 1:
        return {"outcome": "rejected", "detail": detail}
    return {"outcome": "error", "detail": detail}


def _answer(docs: list) -> dict | None:
    """The outcome an `error_message` answer reads as, or None for an answer
    that is none."""
    if docs and docs[0]["Type"] == "error_message":
        text = str(docs[0]["Object"])
        return {"outcome": "refused" if text == NOT_PERMITTED else "error",
                "detail": text}
    return None


async def ls(c, vfs: str | None, path: str | None = None, name: str | None = None, **kw) -> dict:
    """`vfs.ls`: `names` is the entries' names in the order answered."""
    qs = _qs("vfs.ls", vfs, path, name, out="json")
    try:
        docs = await asyncio.wait_for(jsonops.call(c, qs, **kw), DEADLINE)
    except (AstralError, ConnectionError, asyncio.TimeoutError) as e:
        return _failed(e)
    if (out := _answer(docs)) is not None:
        return out
    return {"outcome": "allowed",
            "names": [d["Object"]["Name"] for d in docs
                      if d["Type"] == "mod.vfs.entry"]}


async def stat(c, vfs: str | None, path: str, name: str | None = None, **kw) -> dict:
    """`vfs.stat`: `id` is the entry's ID, `folder` whether it is a folder."""
    qs = _qs("vfs.stat", vfs, path, name, out="json")
    try:
        docs = await asyncio.wait_for(jsonops.call(c, qs, **kw), DEADLINE)
    except (AstralError, ConnectionError, asyncio.TimeoutError) as e:
        return _failed(e)
    if (out := _answer(docs)) is not None:
        return out
    entry = docs[0]["Object"]
    return {"outcome": "allowed", "id": entry["ID"], "folder": bool(entry["Flags"] & 1)}


async def fetch(c, vfs: str | None, path: str, name: str | None = None, **kw) -> bytes:
    """The bytes `vfs.read` answers. A refusal raises `QueryRejected`."""
    async with c.stream(_qs("vfs.read", vfs, path, name), raw=True, **kw) as s:
        return await s.read_bytes()


async def read(c, vfs: str | None, path: str, name: str | None = None, **kw) -> dict:
    """`vfs.read`: `size` and `id`, the Object ID of the bytes it answered."""
    try:
        data = await asyncio.wait_for(fetch(c, vfs, path, name, **kw), DEADLINE)
    except (AstralError, ConnectionError, asyncio.TimeoutError) as e:
        return _failed(e)
    return {"outcome": "allowed", "size": len(data),
            "id": str(object_id_of_bytes(data))}


async def write(c, vfs: str | None, path: str, data: bytes, name: str | None = None, **kw) -> dict:
    """`vfs.write`: `id` is the Object ID of the file after the commit."""
    qs = _qs("vfs.write", vfs, path, name, **{"in": "text", "out": "json"})
    try:
        async def one() -> list:
            async with c.stream(qs, raw=True, **kw) as s:
                await s.send_bytes(b"#[]:" + base64.b64encode(data) + b"\n"
                                   b"#[mod.objects.commit_msg]\n")
                raw = await s.read_bytes()
                return [json.loads(line) for line in raw.decode().splitlines()
                        if line.strip()]
        docs = await asyncio.wait_for(one(), DEADLINE)
    except (ConnectionResetError, ProtocolError) as e:
        return {"outcome": "reset", "detail": f"{type(e).__name__}: {e}"[:300]}
    except (AstralError, ConnectionError, asyncio.TimeoutError) as e:
        return _failed(e)
    if (out := _answer(docs)) is not None:
        return out
    entries = [d["Object"] for d in docs if d["Type"] == "mod.vfs.entry"]
    if not entries:
        return {"outcome": "error", "detail": f"no entry answered: {docs}"}
    return {"outcome": "allowed", "id": entries[0]["ID"]}


async def remove(c, vfs: str | None, path: str, name: str | None = None, **kw) -> dict:
    """`vfs.remove` of a file."""
    qs = _qs("vfs.remove", vfs, path, name, out="json")
    try:
        docs = await asyncio.wait_for(jsonops.call(c, qs, **kw), DEADLINE)
    except (AstralError, ConnectionError, asyncio.TimeoutError) as e:
        return _failed(e)
    if (out := _answer(docs)) is not None:
        return out
    return {"outcome": "allowed"}
