"""How a test reads a node's SwarmState, the set of signed entries a swarm
shares (mod/user/src/swarmstate).

`user.follow_swarm_state` lists a ref `{ID, Kind}` for each entry a node
holds, `user.read_swarm_state_entry` and `objects.load` answer one entry by its
ID, and `user.swarm_requests` lists the requests with their status. The follow,
the read and the requests authorize SeeSwarm; `objects.load` authorizes a reader
of the node's VFS, such as the User.

why objects.load and not vfs.read of the entry's file: vfs.read answers the
raw bytes, which astral-py does not decode.
why a raw query: astral-py has no client for these ops. The node's own JSON
form (lib/jsonops.py) reads whatever the node writes, so an expulsion is the
`Expulsion` of its signed entry: `["Issuer"]`, `["Subject"]`,
`["ExpelledAt"]`, `["RequestID"]`.
"""
import asyncio
from urllib.parse import urlencode

from astral.errors import AstralError

from lib import jsonops, vfsops

# the VFS of a node that holds its SwarmState, one file `/<kind>/<entry ID>` each
VFS = "swarmstate"
EXPULSION = "mod.user.signed_expulsion"
EXPEL_REQUEST = "mod.user.signed_expel_request"
REQUESTS = "user.swarm_requests?out=json"


async def entries(client, **kw) -> dict:
    """The SwarmState of the node `client` is connected to: entry ID -> the
    envelope `{Type, Object}` of the signed entry. An error_message raises
    `jsonops.OpError`. `kw` goes to every query, as `timeout=` does.
    """
    ids = [d["Object"]["ID"] for d in
           await jsonops.stream(client, "user.follow_swarm_state?out=json", **kw)]
    out = {}
    for id_ in ids:
        qs = "objects.load?" + urlencode({"id": id_, "out": "json"})
        (doc,) = await jsonops.call(client, qs, **kw)
        if doc["Type"] == "error_message":
            raise jsonops.OpError(f"{qs}: {doc['Object']}")
        out[id_] = doc
    return out


async def entry(client, id_: str, **kw) -> dict:
    """The envelope `{Type, Object}` that `user.read_swarm_state_entry` answers
    for one entry ID: the signed entry, or an `error_message`. `kw` goes to the
    query, as `target=` does.
    """
    qs = "user.read_swarm_state_entry?" + urlencode({"id": id_, "out": "json"})
    docs = await jsonops.call(client, qs, **kw)
    if not docs:
        raise jsonops.OpError(f"{qs}: the op answered nothing")
    return docs[0]


async def read_entry(client, id_: str, **kw) -> dict:
    """`entry` as an outcome of lib/vfsops.py, for a driver that records a
    refusal: `doc` is the envelope of the entry an allowed read answered."""
    try:
        doc = await asyncio.wait_for(entry(client, id_, **kw), vfsops.DEADLINE)
    except (AstralError, ConnectionError, asyncio.TimeoutError) as e:
        return vfsops.failed(e)
    return vfsops.answer([doc]) or {"outcome": "allowed", "doc": doc}


async def expulsions(client) -> dict:
    """The expulsions in the SwarmState of the node `client` is connected to:
    entry ID -> the `Expulsion` of the signed entry. An error_message raises
    `jsonops.OpError`.
    """
    return {id_: doc["Object"]["Expulsion"]
            for id_, doc in (await entries(client)).items()
            if doc["Type"] == EXPULSION}


async def filed_expel_requests(client, filer: str, subject: str) -> dict:
    """The expel requests `filer` filed for `subject` in the SwarmState of the
    node `client` is connected to: entry ID -> the signed entry, read from the
    entries themselves, whatever their status."""
    return {id_: doc["Object"] for id_, doc in (await entries(client)).items()
            if doc["Type"] == EXPEL_REQUEST
            and doc["Object"]["ExpelRequest"]["FiledBy"] == filer
            and doc["Object"]["ExpelRequest"]["Subject"] == subject}


async def requests(client, **kw) -> list:
    """Every request the node `client` is connected to lists, in the order it
    lists them: `(entry ID, status, the envelope of the signed request)`. The
    status is `open`, `fulfilled` or `expired`. An error_message raises
    `jsonops.OpError`. `kw` goes to the query, as `timeout=` does.

    `user.swarm_requests` answers three envelopes per request, in insertion
    order: its entry ID, its status and the stored signed request.
    """
    docs = await jsonops.stream(client, REQUESTS, **kw)
    return [(id_["Object"], status["Object"], req)
            for id_, status, req in zip(docs[0::3], docs[1::3], docs[2::3])]


async def expel_requests(client) -> dict:
    """The expel requests in the SwarmState of the node `client` is connected
    to: entry ID -> (status, the `ExpelRequest` of the signed entry). An
    error_message raises `jsonops.OpError`.
    """
    return {id_: (status, req["Object"]["ExpelRequest"])
            for id_, status, req in await requests(client)
            if req["Type"] == EXPEL_REQUEST}
