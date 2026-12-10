"""The one fake astral-py client of the selftests: a node that answers each
raw query of lib/jsonops.py.

why one fake: the drivers' libraries reach a node through `client.stream(qs,
raw=True)` alone, so a test needs nothing but the answer to each query and a
record of what was asked and sent.
"""
import asyncio
import inspect
import json

from lib import jsonops


def envelope(type_: str, obj) -> dict:
    """The `{Type, Object}` form in which the node writes an object as JSON."""
    return {"Type": type_, "Object": obj}


def lines(*docs: dict) -> bytes:
    """What the node writes for `docs`: one JSON envelope per line."""
    return b"".join((json.dumps(d) + "\n").encode() for d in docs)


def listing(*requests) -> list:
    """What user.swarm_requests sends for `requests`, each an `(id, status,
    request envelope)`: the entry ID, the status and the request, then eos."""
    docs = []
    for id_, status, request in requests:
        docs += [envelope("object_id.sha256", id_), envelope("mod.user.request_status", status), request]
    return docs + [jsonops.EOS]


class FakeStream:
    """One query of a FakeClient: what was sent on it, and its answer."""

    def __init__(self, client, qs: str, kw: dict):
        self.client, self.qs, self.kw, self.sent = client, qs, kw, []

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        return False

    async def send_bytes(self, data: bytes):
        self.sent.append(json.loads(data))

    async def read_bytes(self) -> bytes:
        reply = self.client.reply
        if callable(reply):
            reply = reply(self.qs)
            if inspect.isawaitable(reply):
                reply = await reply
        if reply is None:
            await asyncio.sleep(3600)
        return reply if isinstance(reply, bytes) else lines(*reply)


class FakeClient:
    """Answers each query with `reply`, and records the queries and streams.

    `reply` is the answer as bytes or as a list of envelopes, a function of the
    query string that returns one of them (awaited when it returns an
    awaitable), or None to answer nothing for ever. A function that returns
    None answers that query nothing for ever.
    """

    def __init__(self, reply):
        self.reply, self.calls, self.streams, self.closed = reply, [], [], False

    def stream(self, qs: str, **kw):
        self.calls.append(qs)
        self.streams.append(FakeStream(self, qs, kw))
        return self.streams[-1]

    def sent(self) -> list:
        """Every envelope sent on any query, in order."""
        return [doc for s in self.streams for doc in s.sent]

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        self.closed = True
        return False
