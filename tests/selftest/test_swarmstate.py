"""lib/swarmstate: the queries the reader sends, and what it answers."""
import json
import unittest

from lib import jsonops, swarmstate

USER = "02" + "ab" * 32
NODE = "03" + "cd" * 32
BAN = {"Issuer": USER, "Subject": NODE, "ExpelledAt": "2026-12-09T00:00:00Z",
       "RequestID": None}
LIST = "user.follow_swarm_state?out=json"


def envelopes(*docs) -> bytes:
    return "".join(json.dumps({"Type": t, "Object": o}) + "\n"
                   for t, o in docs).encode()


def read(id_: str) -> str:
    return f"user.read_swarm_state_entry?id={id_}&out=json"


class FakeStream:
    def __init__(self, reply: bytes):
        self.reply = reply

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        return False

    async def send_bytes(self, data: bytes):
        raise AssertionError("the reader sends no input")

    async def read_bytes(self) -> bytes:
        return self.reply


class FakeClient:
    """Answers each query with the reply mapped to it, and records it."""

    def __init__(self, replies: dict):
        self.replies, self.calls = replies, []

    def stream(self, qs: str, **kw):
        self.calls.append(qs)
        return FakeStream(self.replies[qs])


class TestExpulsions(unittest.IsolatedAsyncioTestCase):
    async def test_only_the_expulsions_are_answered_by_their_entry_ids(self):
        c = FakeClient({
            LIST: envelopes(("object_id.sha256", "id-contract"),
                            ("object_id.sha256", "id-ban"),
                            ("eos", None)),
            read("id-contract"): envelopes(
                ("mod.auth.signed_contract", {"Contract": {"Issuer": USER}})),
            read("id-ban"): envelopes(
                (swarmstate.EXPULSION, {"Expulsion": BAN, "IssuerSig": "sig"})),
        })
        self.assertEqual(await swarmstate.expulsions(c), {"id-ban": BAN})
        self.assertEqual(c.calls, [LIST, read("id-contract"), read("id-ban")])

    async def test_an_empty_set_reads_no_entry(self):
        c = FakeClient({LIST: envelopes(("eos", None))})
        self.assertEqual(await swarmstate.expulsions(c), {})
        self.assertEqual(c.calls, [LIST])

    async def test_a_refused_read_raises(self):
        c = FakeClient({
            LIST: envelopes(("object_id.sha256", "gone"), ("eos", None)),
            read("gone"): envelopes(
                ("error_message", "swarm state entry not found")),
        })
        with self.assertRaises(jsonops.OpError) as caught:
            await swarmstate.expulsions(c)
        self.assertIn("swarm state entry not found", str(caught.exception))

    async def test_a_refused_listing_raises(self):
        c = FakeClient({LIST: envelopes(("error_message", "not permitted"))})
        with self.assertRaises(jsonops.OpError):
            await swarmstate.expulsions(c)


if __name__ == "__main__":
    unittest.main()
