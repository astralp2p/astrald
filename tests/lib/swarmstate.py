"""How a test reads a node's SwarmState, the set of signed entries a swarm
shares (mod/user/src/swarmstate).

`user.follow_swarm_state` lists the IDs of the entries a node holds, and
`user.read_swarm_state_entry` answers one entry by its ID. Both authorize
SeeSwarm, so the User's token or a member's own token reads them.

why a raw query: astral-py has no client for either op. The node's own JSON
form (lib/jsonops.py) reads whatever the node writes, so an expulsion is the
`Expulsion` of its signed entry: `["Issuer"]`, `["Subject"]`,
`["ExpelledAt"]`, `["RequestID"]`.
"""
from urllib.parse import urlencode

from lib import jsonops

EXPULSION = "mod.user.signed_expulsion"


async def expulsions(client) -> dict:
    """The expulsions in the SwarmState of the node `client` is connected to:
    entry ID -> the `Expulsion` of the signed entry. An error_message raises
    `jsonops.OpError`.
    """
    ids = [d["Object"] for d in
           await jsonops.stream(client, "user.follow_swarm_state?out=json")]
    out = {}
    for id_ in ids:
        qs = "user.read_swarm_state_entry?" + urlencode({"id": id_, "out": "json"})
        (doc,) = await jsonops.call(client, qs)
        if doc["Type"] == "error_message":
            raise jsonops.OpError(f"{qs}: {doc['Object']}")
        if doc["Type"] == EXPULSION:
            out[id_] = doc["Object"]["Expulsion"]
    return out
