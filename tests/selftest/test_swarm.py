"""lib/swarm: the user.adopt query the helper sends, and what it answers."""
import json
import re
import unittest
from pathlib import Path
from unittest import mock

from astral.errors import AstralError, RemoteError

from lib import swarm

NODE = "02" + "ab" * 32
SIGNED = {"Contract": {"Issuer": "03" + "cd" * 32, "Subject": NODE},
          "IssuerSig": "sig1", "SubjectSig": "sig2"}


def envelope(type_: str, obj) -> bytes:
    return (json.dumps({"Type": type_, "Object": obj}) + "\n").encode()


class FakeStream:
    def __init__(self, reply: bytes):
        self.reply, self.sent = reply, []

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        return False

    async def send_bytes(self, data: bytes):
        self.sent.append(data)

    async def read_bytes(self) -> bytes:
        return self.reply


class FakeClient:
    """Records each query and its keywords; answers every one with `reply`."""

    def __init__(self, reply: bytes):
        self.reply, self.calls, self.streams, self.closed = reply, [], [], False

    def stream(self, qs: str, **kw):
        self.calls.append((qs, kw))
        self.streams.append(FakeStream(self.reply))
        return self.streams[-1]

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        self.closed = True
        return False


def answering(obj=SIGNED) -> FakeClient:
    return FakeClient(envelope("mod.auth.signed_contract", obj))


class TestAdopt(unittest.IsolatedAsyncioTestCase):
    async def test_a_node_is_named_by_its_identity_and_adopted_as_a_member(self):
        c = answering()
        signed = await swarm.adopt(c, {"identity": NODE, "endpoint": "x"})
        self.assertEqual(signed, SIGNED)
        self.assertEqual(c.calls, [(
            f"user.adopt?identity={NODE}&tier=member&out=json", {"raw": True})])
        self.assertEqual(c.streams[0].sent, [], "the op reads no input")

    async def test_a_name_goes_out_as_given_and_escaped_like_go_does(self):
        c = answering()
        await swarm.adopt(c, ".some-alias")
        await swarm.adopt(c, "a b&c=d")
        await swarm.adopt(c, "0" * 66)
        self.assertEqual([qs for qs, _ in c.calls], [
            "user.adopt?identity=.some-alias&tier=member&out=json",
            "user.adopt?identity=a+b%26c%3Dd&tier=member&out=json",
            f"user.adopt?identity={'0' * 66}&tier=member&out=json"])

    async def test_a_tier_and_the_query_keywords_reach_the_client(self):
        c = answering()
        await swarm.adopt(c, NODE, "privileged_member", timeout=30.0, target=NODE)
        (qs, kw), = c.calls
        self.assertEqual(
            qs, f"user.adopt?identity={NODE}&tier=privileged_member&out=json")
        self.assertEqual(kw, {"raw": True, "timeout": 30.0, "target": NODE})

    async def test_a_refusal_raises_what_the_astral_py_client_raised(self):
        c = FakeClient(envelope("error_message", "node already claimed"))
        with self.assertRaises(RemoteError) as caught:
            await swarm.adopt(c, NODE)
        e = caught.exception
        self.assertIsInstance(e, AstralError)
        self.assertEqual(e.message, "node already claimed")
        self.assertIn("node already claimed", str(e))

    async def test_an_op_that_answers_nothing_is_a_failure_not_a_contract(self):
        with self.assertRaises(RemoteError) as caught:
            await swarm.adopt(FakeClient(b""), NODE)
        self.assertIn("answered nothing", caught.exception.message)


class TestAdmit(unittest.IsolatedAsyncioTestCase):
    async def test_the_carrier_is_dialled_with_the_token_given_and_closed(self):
        c = answering()
        dialled = []

        async def connect(endpoint, token=None):
            dialled.append((endpoint, token))
            return c

        carrier = {"endpoint": "unix:/tmp/a.sock", "token": "node-token",
                   "identity": "02" + "11" * 32}
        with mock.patch.object(swarm.astral, "connect", connect):
            signed = await swarm.admit(carrier, {"identity": NODE}, "user-token",
                                       timeout=60.0)
        self.assertEqual(signed, SIGNED)
        self.assertEqual(dialled, [("unix:/tmp/a.sock", "user-token")])
        self.assertEqual(c.calls, [(
            f"user.adopt?identity={NODE}&tier=member&out=json",
            {"raw": True, "timeout": 60.0})])
        self.assertTrue(c.closed)

    async def test_a_refusal_still_closes_the_connection(self):
        c = FakeClient(envelope("error_message", "not permitted"))

        async def connect(endpoint, token=None):
            return c

        with mock.patch.object(swarm.astral, "connect", connect):
            with self.assertRaises(RemoteError):
                await swarm.admit({"endpoint": "e"}, NODE, "t", "trusted")
        self.assertTrue(c.closed)
        self.assertIn("tier=trusted", c.calls[0][0])


class TestShipped(unittest.TestCase):
    def test_no_driver_or_oracle_calls_a_removed_membership_client(self):
        # why: astral-py has no `adopt`, `request_membership` or
        # `accept_membership` client, so a call to one dies in the driver with
        # an AttributeError. A node joins through lib.swarm.admit.
        removed = re.compile(r"\.user\.(adopt|request_membership|accept_membership)\(")
        e2e = Path(__file__).resolve().parents[1] / "e2e"
        calls = [f"{path.relative_to(e2e)}:{n}"
                 for path in sorted(e2e.glob("*/*.py"))
                 for n, line in enumerate(path.read_text().splitlines(), 1)
                 if removed.search(line)]
        self.assertEqual(calls, [])


if __name__ == "__main__":
    unittest.main()
