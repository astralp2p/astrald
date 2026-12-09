"""lib/policy: the setter queries the helpers send, and how a refusal reads."""
import re
import unittest
from pathlib import Path

from astral.errors import AstralError, RemoteError

from lib import policy
from selftest.test_swarm import FakeClient, envelope

NODE = "02" + "ab" * 32
SETTERS = {
    "user.set_swarm_join_policy": policy.set_swarm_join_policy,
    "user.set_contract_accept_policy": policy.set_contract_accept_policy,
    "apphost.set_app_register_policy": policy.set_app_register_policy,
}


def acking() -> FakeClient:
    return FakeClient(envelope("ack", {}))


class TestPolicySetterQueryShape(unittest.IsolatedAsyncioTestCase):
    async def test_each_setter_names_its_op_the_delegate_and_its_timeout(self):
        for op, setter in SETTERS.items():
            with self.subTest(op=op):
                c = acking()
                self.assertIsNone(
                    await setter(c, NODE, "x.decide", delegate_timeout="3s"))
                self.assertEqual(c.calls, [(
                    f"{op}?identity={NODE}&operation=x.decide&timeout=3s&out=json",
                    {"raw": True})])
                self.assertEqual(c.streams[0].sent, [], "the op reads no input")

    async def test_no_delegate_clears_it_and_sends_no_empty_argument(self):
        for op, setter in SETTERS.items():
            with self.subTest(op=op):
                c = acking()
                await setter(c)
                self.assertEqual(c.calls, [(f"{op}?out=json", {"raw": True})])

    async def test_no_delegate_timeout_leaves_the_node_default(self):
        c = acking()
        await policy.set_swarm_join_policy(c, ".alias", "a b&c")
        self.assertEqual(c.calls[0][0], "user.set_swarm_join_policy?identity=.alias"
                         "&operation=a+b%26c&out=json")

    async def test_the_query_timeout_and_target_are_not_the_delegate_timeout(self):
        c = acking()
        await policy.set_app_register_policy(c, NODE, "x.decide", "3s",
                                              timeout=15.0, target=NODE)
        (qs, kw), = c.calls
        self.assertIn("&timeout=3s&", qs)
        self.assertEqual(kw, {"raw": True, "timeout": 15.0, "target": NODE})


class TestPolicySetterRaisesRemoteErrorOnRefusal(unittest.IsolatedAsyncioTestCase):
    async def test_a_refusal_raises_what_the_astral_py_client_raised(self):
        for op, setter in SETTERS.items():
            with self.subTest(op=op):
                c = FakeClient(envelope("error_message", "not permitted"))
                with self.assertRaises(RemoteError) as caught:
                    await setter(c, NODE, "x.decide")
                e = caught.exception
                self.assertIsInstance(e, AstralError)
                self.assertEqual(e.message, "not permitted")
                self.assertEqual(e.query, c.calls[0][0])
                self.assertIn("not permitted", str(e))

    async def test_an_op_that_answers_nothing_is_a_failure_not_an_ack(self):
        with self.assertRaises(RemoteError) as caught:
            await policy.set_swarm_join_policy(FakeClient(b""))
        self.assertIn("answered nothing", caught.exception.message)


class TestShipped(unittest.TestCase):
    def test_no_driver_or_oracle_calls_a_removed_policy_client(self):
        # why: astral-py has no policy setter client, so a call to one dies in
        # the driver with an AttributeError. A driver sets a delegate through
        # lib.policy.
        removed = re.compile(r"\.(user|apphost)\.set_(swarm_join|swarm_invite|"
                             r"contract_accept|app_register)_policy\(")
        e2e = Path(__file__).resolve().parents[1] / "e2e"
        calls = [f"{path.relative_to(e2e)}:{n}"
                 for path in sorted(e2e.glob("*/*.py"))
                 for n, line in enumerate(path.read_text().splitlines(), 1)
                 if removed.search(line)]
        self.assertEqual(calls, [])


if __name__ == "__main__":
    unittest.main()
