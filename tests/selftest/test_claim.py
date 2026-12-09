"""lib/claim: the claim contract a driver probes the guard with, and the
bootstrap call."""
import asyncio
import json
import time
import unittest

from lib import claim, jsonops

USER = "03" + "aa" * 32
NODE = "02" + "bb" * 32
HOUR = 3600
# astrald mod/user/module.go: MinimalContractLength, DefaultContractValidity
# and mod/auth/src/sign_contract_guard.go: claimExpirySlack.
FLOOR = HOUR
CEILING = 365 * 24 * HOUR + HOUR


class FakeStream:
    def __init__(self, reply: list):
        self.reply, self.sent = reply, []

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        return False

    async def send_bytes(self, data: bytes):
        self.sent.append(json.loads(data))

    async def read_bytes(self) -> bytes:
        return b"".join((json.dumps(d) + "\n").encode() for d in self.reply)


class FakeClient:
    """Answers every query with `reply`; records the queries and what was sent."""

    def __init__(self, reply: list):
        self.reply, self.calls, self.streams = reply, [], []

    def stream(self, qs: str, **kw):
        self.calls.append(qs)
        self.streams.append(FakeStream(self.reply))
        return self.streams[-1]


def expires_in(contract) -> float:
    return int(contract.expires_at) / 1e9 - time.time()


class TestClaimContract(unittest.TestCase):
    def test_a_claim_is_one_privileged_permit_from_the_user_to_the_node(self):
        c = claim.claim_contract(USER, NODE)
        self.assertEqual((str(c.issuer), str(c.subject)), (USER, NODE))
        self.assertEqual([(p.action, p.delegation, p.constraints) for p in c.permits],
                         [("mod.user.privileged_member_action", 0, None)])
        self.assertIsNone(c.request_id)

    def test_the_default_expiry_is_inside_the_window_the_claim_rule_signs(self):
        left = expires_in(claim.claim_contract(USER, NODE))
        self.assertGreater(left, FLOOR)
        self.assertLessEqual(left, CEILING)

    def test_a_century_is_past_the_window(self):
        self.assertGreater(expires_in(claim.claim_contract(USER, NODE, hours=876000)), CEILING)

    def test_the_node_is_the_one_the_session_answers_for_itself(self):
        class Apphost:
            async def whoami(self):
                return NODE

        class Client:
            apphost = Apphost()

        c = asyncio.run(claim.new_claim_contract(Client(), user=USER))
        self.assertEqual((str(c.issuer), str(c.subject)), (USER, NODE))


class TestBootstrap(unittest.IsolatedAsyncioTestCase):
    ANSWER = {"Identity": USER, "Mnemonic": "", "Token": "t"}

    def client(self) -> FakeClient:
        return FakeClient([{"Type": "mod.user.bootstrap_result", "Object": self.ANSWER}])

    async def test_without_words_the_node_generates_them(self):
        c = self.client()
        self.assertEqual(await claim.bootstrap(c), self.ANSWER)
        self.assertEqual(c.calls, ["user.bootstrap?generate=true&out=json"])
        self.assertEqual(c.streams[0].sent, [])

    async def test_given_words_travel_in_the_body(self):
        c = self.client()
        await claim.bootstrap(c, "abandon about")
        self.assertEqual(c.calls, ["user.bootstrap?in=json&out=json"])
        self.assertEqual(c.streams[0].sent, [{"Type": "string16", "Object": "abandon about"}])

    async def test_a_claimed_node_refuses(self):
        c = FakeClient([{"Type": "error_message", "Object": "node already claimed"}])
        with self.assertRaises(jsonops.OpError):
            await claim.bootstrap(c)


if __name__ == "__main__":
    unittest.main()
