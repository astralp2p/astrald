"""lib/registration: the apphost.register query the helper sends, and what it
answers."""
import json
import unittest

from astral.errors import RemoteError

from lib import registration
from selftest.test_swarm import FakeClient, envelope

TOKEN = {"Identity": "02" + "ab" * 32, "Token": "t0k3n",
         "ExpiresAt": "2036-12-09T00:00:00Z"}
BODY = {"Type": "mod.apphost.register_request", "Object": {"Name": "probe"}}


def answering() -> FakeClient:
    return FakeClient(envelope("apphost.access_token", TOKEN))


class TestRegister(unittest.IsolatedAsyncioTestCase):
    async def test_the_nonce_goes_out_as_an_argument_and_the_name_in_the_body(self):
        c = answering()
        token = await registration.register(c, "probe", "f00d", timeout=30.0)
        self.assertEqual(token, TOKEN)
        self.assertEqual(c.calls, [(
            "apphost.register?nonce=f00d&in=json&out=json",
            {"raw": True, "timeout": 30.0})])
        self.assertEqual([json.loads(b) for b in c.streams[0].sent], [BODY])

    async def test_a_call_without_a_nonce_names_none(self):
        # why: an empty nonce argument would read as a nonce to a node that
        # hashed it, and a call without one must never re-attach
        c = answering()
        await registration.register(c, "probe")
        await registration.register(c, "probe", "")
        self.assertEqual([qs for qs, _ in c.calls],
                         ["apphost.register?in=json&out=json"] * 2)

    async def test_a_refusal_raises_the_nodes_own_text(self):
        text = "registration declined: this node is unclaimed and " \
               "register_self_approve is off"
        c = FakeClient(envelope("error_message", text))
        with self.assertRaises(RemoteError) as caught:
            await registration.register(c, "probe")
        self.assertEqual(caught.exception.message, text)


if __name__ == "__main__":
    unittest.main()
