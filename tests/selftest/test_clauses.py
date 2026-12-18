"""lib/clauses: an app asks its host for clauses, and the User answers."""
import asyncio
import unittest
from unittest import mock

from lib import clauses, jsonops
from selftest.fakes import FakeClient, envelope, listing

USER_TOKEN = "user-token"
APP = "02" + "aa" * 32
OTHER = "02" + "bb" * 32
REQ1, REQ2 = "datax", "datay"
CONTRACT = {"Contract": {"Issuer": "03" + "dd" * 32, "Subject": APP}}


def contract_request(identity: str) -> dict:
    return envelope(clauses.CONTRACT_REQUEST, {"ContractRequest": {"Identity": identity}})


def connecting(clients: dict):
    async def connect(endpoint, token=None):
        return clients[endpoint]
    return mock.patch.object(clauses.astral, "connect", connect)


class TestRequestContract(unittest.IsolatedAsyncioTestCase):
    async def test_each_clause_is_one_envelope_ended_by_eos_and_the_contract_is_answered(self):
        async def script(qs):
            return [envelope("object_id.sha256", REQ1), envelope(clauses.CONTRACT, CONTRACT), jsonops.EOS]
        host = FakeClient(script)
        with connecting({"host": host}):
            got = await clauses.request_contract("host", "app-token", ["mod.test.a", "mod.test.b"])
        self.assertEqual(got, CONTRACT)
        self.assertEqual(host.calls, ["apphost.request_contract?in=json&out=json"])
        self.assertEqual(host.sent(), [clauses.clause("mod.test.a"), clauses.clause("mod.test.b"), jsonops.EOS])

    async def test_a_clause_envelope_is_sent_as_it_is(self):
        async def script(qs):
            return [envelope("object_id.sha256", REQ1), envelope(clauses.CONTRACT, CONTRACT), jsonops.EOS]
        host = FakeClient(script)
        discovery = clauses.discovery_clause("echo", "echo-2")
        with connecting({"host": host}):
            await clauses.request_contract("host", "app-token", ["mod.test.a", discovery])
        self.assertEqual(host.sent(), [clauses.clause("mod.test.a"), discovery, jsonops.EOS])

    async def test_a_refusal_raises(self):
        async def script(qs):
            return [envelope("error_message", "invalid clause: mod.objects.store_object_action: not grantable")]
        with connecting({"host": FakeClient(script)}):
            with self.assertRaisesRegex(jsonops.OpError, "not grantable"):
                await clauses.request_contract("host", "app-token", ["mod.test.a"])

    async def test_an_answer_without_a_contract_raises(self):
        async def script(qs):
            return [envelope("object_id.sha256", REQ1), jsonops.EOS]
        with connecting({"host": FakeClient(script)}):
            with self.assertRaisesRegex(jsonops.OpError, "no contract"):
                await clauses.request_contract("host", "app-token", ["mod.test.a"])


class TestDiscoveryClause(unittest.TestCase):
    def test_it_scopes_the_services_to_any_node_with_one_rule(self):
        self.assertEqual(clauses.discovery_clause("a", "b"), {
            "Type": "mod.auth.clause",
            "Object": {"Type": "mod.services.discover_service_action",
                       "Constraints": [{"Type": "mod.services.discovery_scope",
                                        "Object": {"Rules": [{"Nodes": [], "Services": ["a", "b"]}]}}]}})


class TestOpenRequests(unittest.IsolatedAsyncioTestCase):
    async def test_only_the_open_contract_requests_for_the_app_are_listed(self):
        async def script(qs):
            return listing((REQ1, "open", contract_request(APP)),
                           (REQ2, "open", contract_request(OTHER)),
                           ("datax2", "fulfilled", contract_request(APP)),
                           ("dataj", "open", envelope("mod.user.signed_join_request", {})))
        self.assertEqual(await clauses.open_requests(FakeClient(script), APP), [REQ1])


class TestGrant(unittest.IsolatedAsyncioTestCase):
    async def test_the_user_answers_the_request_the_app_waits_on(self):
        answered = asyncio.Event()

        async def host_script(qs):
            await answered.wait()
            return [envelope("object_id.sha256", REQ1), envelope(clauses.CONTRACT, CONTRACT), jsonops.EOS]

        async def key_script(qs):
            if qs.startswith("user.swarm_requests"):
                return listing((REQ1, "open", contract_request(APP)))
            answered.set()
            return [envelope("mod.user.signed_approval", {})]

        host, key = FakeClient(host_script), FakeClient(key_script)
        with connecting({"host": host, "key": key}):
            got = await clauses.grant("host", "app-token", APP, USER_TOKEN, ["mod.test.a"], key_endpoint="key", window=5)
        self.assertEqual(got, CONTRACT)
        self.assertIn(f"user.answer_request?id={REQ1}&answer=approve&as=user&out=json", key.calls)

    async def test_a_refused_answer_ends_the_wait_with_the_refusal(self):
        async def host_script(qs):
            await asyncio.sleep(3600)

        async def key_script(qs):
            if qs.startswith("user.swarm_requests"):
                return listing((REQ1, "open", contract_request(APP)))
            return [envelope("error_message", "no power")]

        with connecting({"host": FakeClient(host_script), "key": FakeClient(key_script)}), \
                mock.patch.object(clauses, "POLL", 0.01):
            with self.assertRaisesRegex(TimeoutError, "no power"):
                await clauses.grant("host", "app-token", APP, USER_TOKEN, ["mod.test.a"], key_endpoint="key", window=0.3)


class FakeObjects:
    """objects.contains that refuses `refusals` times, then answers false."""

    def __init__(self, refusals: int):
        self.refusals, self.calls = refusals, []

    async def contains(self, repo, id_, target=None):
        self.calls.append((repo, id_, target))
        if len(self.calls) <= self.refusals:
            raise clauses.astral.errors.RemoteError("not permitted")
        return False


class FakeApphost:
    async def register(self, name=None, vfs=None):
        self.asked = (name, vfs)
        return mock.Mock(token="app-token", identity=APP)


class FakeNode:
    """A client of one node: its objects and apphost, and the tokens it was
    connected with."""

    def __init__(self, refusals: int = 0):
        self.objects, self.apphost, self.tokens = FakeObjects(refusals), FakeApphost(), []

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        return False


def connecting_nodes(nodes: dict):
    async def connect(endpoint, token=None):
        nodes[endpoint].tokens.append(token)
        return nodes[endpoint]
    return mock.patch.object(clauses.astral, "connect", connect)


class TestAdmitted(unittest.IsolatedAsyncioTestCase):
    async def test_a_refusal_is_retried_until_the_target_answers(self):
        host = FakeNode(refusals=2)
        with connecting_nodes({"host": host}), mock.patch.object(clauses, "POLL", 0.01):
            await clauses.admitted("host", "app-token", "target-id", window=5)
        self.assertEqual(host.objects.calls, [("local", clauses.PROBE, "target-id")] * 3)
        self.assertEqual(host.tokens, ["app-token"])

    async def test_no_answer_within_the_window_raises_the_last_refusal(self):
        with connecting_nodes({"host": FakeNode(refusals=10**6)}), mock.patch.object(clauses, "POLL", 0.01):
            with self.assertRaisesRegex(TimeoutError, "not permitted"):
                await clauses.admitted("host", "app-token", "target-id", window=0.1)


class TestObjectReader(unittest.IsolatedAsyncioTestCase):
    async def test_the_host_registers_the_app_and_the_target_approves_and_answers_it(self):
        host = FakeNode()
        granted = mock.AsyncMock(return_value=CONTRACT)
        with connecting_nodes({"host": host}), mock.patch.object(clauses, "grant", granted):
            got = await clauses.object_reader({"endpoint": "host", "token": "host-token"},
                                              {"endpoint": "key", "identity": "target-id"},
                                              USER_TOKEN, "reader")
        self.assertEqual(got, "app-token")
        self.assertEqual(host.apphost.asked, ("reader", False))
        granted.assert_awaited_once_with("host", "app-token", APP, USER_TOKEN,
                                         [clauses.READ_OBJECT, clauses.SEARCH_OBJECT], key_endpoint="key", as_="node")
        self.assertEqual(host.tokens, ["host-token", "app-token"])
        self.assertEqual(host.objects.calls, [("local", clauses.PROBE, "target-id")])


if __name__ == "__main__":
    unittest.main()
