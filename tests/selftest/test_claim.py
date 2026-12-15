"""lib/claim: the claim contract a driver probes the guard with, and the
bootstrap call."""
import time
import unittest

from lib import claim, jsonops
from selftest.fakes import FakeClient

USER = "03" + "aa" * 32
NODE = "02" + "bb" * 32
HOUR = 3600
# astrald mod/user/module.go: DefaultContractValidity.
DEFAULT = 365 * 24 * HOUR


def expires_in(contract) -> float:
    return int(contract.expires_at) / 1e9 - time.time()


class TestClaimContract(unittest.TestCase):
    def test_a_claim_is_a_membership_with_both_powers_from_the_user_to_the_node(self):
        c = claim.claim_contract(USER, NODE)
        self.assertEqual((str(c.issuer), str(c.subject)), (USER, NODE))
        self.assertEqual([(p.action, p.delegation, p.constraints) for p in c.permits],
                         [("mod.user.member_action", 0, None),
                          ("mod.user.manage_swarm_action", 0, None),
                          ("mod.user.manage_user_data_action", 0, None)])
        self.assertIsNone(c.request_id)

    def test_the_default_expiry_is_the_default_validity_of_a_membership(self):
        self.assertAlmostEqual(expires_in(claim.claim_contract(USER, NODE)), DEFAULT, delta=HOUR)

    def test_hours_set_the_expiry(self):
        self.assertAlmostEqual(expires_in(claim.claim_contract(USER, NODE, hours=876000)),
                               876000 * HOUR, delta=HOUR)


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
