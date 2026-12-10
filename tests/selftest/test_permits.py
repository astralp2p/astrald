"""lib/permits: an app asks its host for permits, and the User answers."""
import asyncio
import json
import unittest
from unittest import mock

from lib import jsonops, permits

USER_TOKEN = "user-token"
APP = "02" + "aa" * 32
OTHER = "02" + "bb" * 32
REQ1, REQ2 = "datax", "datay"
CONTRACT = {"Contract": {"Issuer": "03" + "dd" * 32, "Subject": APP}}


def envelope(type_: str, obj) -> dict:
    return {"Type": type_, "Object": obj}


def contract_request(identity: str) -> dict:
    return envelope(permits.CONTRACT_REQUEST, {"ContractRequest": {"Identity": identity}})


def listing(*requests) -> list:
    docs = []
    for id_, status, request in requests:
        docs += [envelope("object_id.sha256", id_), envelope("mod.user.request_status", status), request]
    return docs + [jsonops.EOS]


class FakeStream:
    def __init__(self, client, qs):
        self.client, self.qs = client, qs

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        return False

    async def send_bytes(self, data: bytes):
        self.client.sent.append(json.loads(data))

    async def read_bytes(self) -> bytes:
        return b"".join((json.dumps(d) + "\n").encode() for d in await self.client.script(self.qs))


class FakeClient:
    """Answers each query with `script(qs)`, a list of envelopes."""

    def __init__(self, script):
        self.script, self.calls, self.sent = script, [], []

    def stream(self, qs: str, **kw):
        self.calls.append(qs)
        return FakeStream(self, qs)

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        return False


def connecting(clients: dict):
    async def connect(endpoint, token=None):
        return clients[endpoint]
    return mock.patch.object(permits.astral, "connect", connect)


class TestRequestContract(unittest.IsolatedAsyncioTestCase):
    async def test_each_permit_is_one_envelope_ended_by_eos_and_the_contract_is_answered(self):
        async def script(qs):
            return [envelope("object_id.sha256", REQ1), envelope(permits.CONTRACT, CONTRACT), jsonops.EOS]
        host = FakeClient(script)
        with connecting({"host": host}):
            got = await permits.request_contract("host", "app-token", ["mod.auth.a", "mod.auth.b"])
        self.assertEqual(got, CONTRACT)
        self.assertEqual(host.calls, ["apphost.request_contract?in=json&out=json"])
        self.assertEqual(host.sent, [permits.permit("mod.auth.a"), permits.permit("mod.auth.b"), jsonops.EOS])

    async def test_a_permit_envelope_is_sent_as_it_is(self):
        async def script(qs):
            return [envelope("object_id.sha256", REQ1), envelope(permits.CONTRACT, CONTRACT), jsonops.EOS]
        host = FakeClient(script)
        discovery = permits.discovery_permit("echo", "echo-2")
        with connecting({"host": host}):
            await permits.request_contract("host", "app-token", ["mod.auth.a", discovery])
        self.assertEqual(host.sent, [permits.permit("mod.auth.a"), discovery, jsonops.EOS])

    async def test_a_refusal_raises(self):
        async def script(qs):
            return [envelope("error_message", "action not requestable")]
        with connecting({"host": FakeClient(script)}):
            with self.assertRaisesRegex(jsonops.OpError, "action not requestable"):
                await permits.request_contract("host", "app-token", ["mod.auth.a"])

    async def test_an_answer_without_a_contract_raises(self):
        async def script(qs):
            return [envelope("object_id.sha256", REQ1), jsonops.EOS]
        with connecting({"host": FakeClient(script)}):
            with self.assertRaisesRegex(jsonops.OpError, "no contract"):
                await permits.request_contract("host", "app-token", ["mod.auth.a"])


class TestDiscoveryPermit(unittest.TestCase):
    def test_it_scopes_the_services_to_any_node_with_one_rule(self):
        self.assertEqual(permits.discovery_permit("a", "b"), {
            "Type": "mod.auth.permit",
            "Object": {"Action": "mod.services.service_discovery_action",
                       "Constraints": [{"Type": "mod.services.discovery_scope",
                                        "Object": {"Rules": [{"Nodes": [], "Services": ["a", "b"]}]}}]}})


class TestOpenRequests(unittest.IsolatedAsyncioTestCase):
    async def test_only_the_open_contract_requests_for_the_app_are_listed(self):
        async def script(qs):
            return listing((REQ1, "open", contract_request(APP)),
                           (REQ2, "open", contract_request(OTHER)),
                           ("datax2", "fulfilled", contract_request(APP)),
                           ("dataj", "open", envelope("mod.user.signed_join_request", {})))
        self.assertEqual(await permits.open_requests(FakeClient(script), APP), [REQ1])


class TestGrant(unittest.IsolatedAsyncioTestCase):
    async def test_the_user_answers_the_request_the_app_waits_on(self):
        answered = asyncio.Event()

        async def host_script(qs):
            await answered.wait()
            return [envelope("object_id.sha256", REQ1), envelope(permits.CONTRACT, CONTRACT), jsonops.EOS]

        async def key_script(qs):
            if qs.startswith("user.swarm_requests"):
                return listing((REQ1, "open", contract_request(APP)))
            answered.set()
            return [envelope("mod.user.signed_approval", {})]

        host, key = FakeClient(host_script), FakeClient(key_script)
        with connecting({"host": host, "key": key}):
            got = await permits.grant("host", "app-token", APP, USER_TOKEN, ["mod.auth.a"], key_endpoint="key", window=5)
        self.assertEqual(got, CONTRACT)
        self.assertIn(f"user.answer_request?id={REQ1}&answer=approve&out=json", key.calls)

    async def test_a_refused_answer_ends_the_wait_with_the_refusal(self):
        async def host_script(qs):
            await asyncio.sleep(3600)

        async def key_script(qs):
            if qs.startswith("user.swarm_requests"):
                return listing((REQ1, "open", contract_request(APP)))
            return [envelope("error_message", "no power")]

        with connecting({"host": FakeClient(host_script), "key": FakeClient(key_script)}), \
                mock.patch.object(permits, "POLL", 0.01):
            with self.assertRaisesRegex(TimeoutError, "no power"):
                await permits.grant("host", "app-token", APP, USER_TOKEN, ["mod.auth.a"], key_endpoint="key", window=0.3)


class FakeObjects:
    """objects.contains that refuses `refusals` times, then answers false."""

    def __init__(self, refusals: int):
        self.refusals, self.calls = refusals, []

    async def contains(self, repo, id_, target=None):
        self.calls.append((repo, id_, target))
        if len(self.calls) <= self.refusals:
            raise permits.astral.errors.RemoteError("not permitted")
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
    return mock.patch.object(permits.astral, "connect", connect)


class TestAdmitted(unittest.IsolatedAsyncioTestCase):
    async def test_a_refusal_is_retried_until_the_target_answers(self):
        host = FakeNode(refusals=2)
        with connecting_nodes({"host": host}), mock.patch.object(permits, "POLL", 0.01):
            await permits.admitted("host", "app-token", "target-id", window=5)
        self.assertEqual(host.objects.calls, [("local", permits.PROBE, "target-id")] * 3)
        self.assertEqual(host.tokens, ["app-token"])

    async def test_no_answer_within_the_window_raises_the_last_refusal(self):
        with connecting_nodes({"host": FakeNode(refusals=10**6)}), mock.patch.object(permits, "POLL", 0.01):
            with self.assertRaisesRegex(TimeoutError, "not permitted"):
                await permits.admitted("host", "app-token", "target-id", window=0.1)


class TestObjectReader(unittest.IsolatedAsyncioTestCase):
    async def test_the_host_registers_the_app_and_the_target_approves_and_answers_it(self):
        host = FakeNode()
        granted = mock.AsyncMock(return_value=CONTRACT)
        with connecting_nodes({"host": host}), mock.patch.object(permits, "grant", granted):
            got = await permits.object_reader({"endpoint": "host", "token": "host-token"},
                                              {"endpoint": "key", "identity": "target-id"},
                                              USER_TOKEN, "reader")
        self.assertEqual(got, "app-token")
        self.assertEqual(host.apphost.asked, ("reader", False))
        granted.assert_awaited_once_with("host", "app-token", APP, USER_TOKEN,
                                         [permits.SEE_OBJECTS], key_endpoint="key")
        self.assertEqual(host.tokens, ["host-token", "app-token"])
        self.assertEqual(host.objects.calls, [("local", permits.PROBE, "target-id")])


if __name__ == "__main__":
    unittest.main()
