"""lib/swarm: the join and the answer `admit` sends, the calls `introduce` and `adopt` make, and the endpoints `link` teaches."""
import asyncio
import unittest
from unittest import mock

from astral.errors import AstralError, RemoteError

from lib import joinreq, jsonops, swarm
from selftest.fakes import FakeClient, envelope, listing

NODE = "02" + "ab" * 32
SIGNED = {"Contract": {"Issuer": "03" + "cd" * 32, "Subject": NODE},
          "IssuerSig": "sig1", "SubjectSig": "sig2"}


JOINER = "02" + "11" * 32
CARRIER = "03" + "22" * 32
USER = "03" + "33" * 32
REQUEST = "data1" + "x" * 4
PROPOSAL = "data1" + "p" * 4


def open_request() -> list:
    """What user.swarm_requests sends for one open join request of JOINER."""
    request = {"JoinRequest": {"Joiner": JOINER, "Carrier": CARRIER, "Powers": ""}}
    return listing((REQUEST, "open", envelope(joinreq.JOIN_REQUEST, request)))


def proposing(script):
    """`script` on a node whose SwarmState holds the User's proposal of the
    membership that answers REQUEST, which `joinreq.answer_join` reads."""
    proposal = envelope(joinreq.PROPOSAL, {"ContractProposal": {
        "Contract": {"Issuer": USER, "Subject": JOINER, "RequestID": REQUEST},
        "ProposedBy": CARRIER}, "ProposedBySig": {}})

    def node(qs):
        if qs.startswith("user.follow_swarm_state"):
            return [envelope("mod.user.swarm_state_ref", {"ID": PROPOSAL, "Kind": joinreq.PROPOSAL}),
                    jsonops.EOS]
        if qs.startswith("objects.load"):
            return [proposal]
        return script(qs)
    return node


class Dialling:
    """A carrier and a joiner, and connections that are clients over a script."""
    carrier = {"endpoint": "unix:/tmp/carrier.sock", "token": "carrier-token", "identity": CARRIER}
    joiner = {"endpoint": "unix:/tmp/joiner.sock", "token": "joiner-token", "identity": JOINER}

    def connecting(self, script):
        """Every connection is its own client over `script`; keeps (endpoint, token, client)."""
        self.dialled = []

        async def connect(endpoint, token=None):
            self.dialled.append((endpoint, token, FakeClient(script)))
            return self.dialled[-1][2]

        return mock.patch.object(swarm.astral, "connect", connect)


class TestAdmit(Dialling, unittest.IsolatedAsyncioTestCase):
    def queries(self, endpoint: str) -> list:
        return [qs for e, _, c in self.dialled if e == endpoint for qs in c.calls]

    async def test_the_joiner_joins_as_itself_and_the_user_answers_on_the_carrier(self):
        def script(qs):
            if qs.startswith("user.swarm_requests"):
                return open_request()
            if qs.startswith("user.answer_request"):
                return [envelope("mod.user.contract_signature", {})]
            return [envelope("mod.auth.signed_contract", SIGNED)]

        with self.connecting(proposing(script)), mock.patch.object(joinreq, "POLL", 0):
            signed = await swarm.admit(self.carrier, self.joiner, "user-token", "manage_user_data", timeout=30.0)
        self.assertEqual(signed, SIGNED)
        self.assertEqual(self.queries(self.joiner["endpoint"]),
                         [f"user.join?node={CARRIER}&powers=manage_user_data&out=json"])
        self.assertEqual(self.queries(self.carrier["endpoint"]),
                         ["user.swarm_requests?out=json", "user.follow_swarm_state?out=json",
                          f"objects.load?id={PROPOSAL}&out=json",
                          f"user.answer_request?id={REQUEST}&answer=approve&as=user&out=json"])
        self.assertEqual({(e, t) for e, t, _ in self.dialled},
                         {(self.joiner["endpoint"], "joiner-token"),
                          (self.carrier["endpoint"], "user-token")})
        self.assertTrue(all(c.closed for _, _, c in self.dialled))

    async def test_a_refusal_of_the_join_raises_what_the_astral_py_client_raised(self):
        def script(qs):
            if qs.startswith("user.join"):
                return [envelope("error_message", "join request declined")]
            return listing()

        with self.connecting(script), mock.patch.object(joinreq, "POLL", 0.01):
            with self.assertRaises(RemoteError) as caught:
                await swarm.admit(self.carrier, self.joiner, "user-token")
        e = caught.exception
        self.assertIsInstance(e, AstralError)
        self.assertEqual(e.message, "join request declined")
        self.assertIn(f"user.join?node={CARRIER}&powers=", str(e))

    async def test_a_refusal_of_the_answer_raises_and_the_join_is_left(self):
        def script(qs):
            if qs.startswith("user.swarm_requests"):
                return open_request()
            if qs.startswith("user.answer_request"):
                return [envelope("error_message", "not permitted")]
            return None

        with self.connecting(proposing(script)), mock.patch.object(joinreq, "POLL", 0):
            with self.assertRaises(RemoteError) as caught:
                await swarm.admit(self.carrier, self.joiner, self.carrier["token"])
        self.assertEqual(caught.exception.message, "not permitted")
        joins = [c for e, _, c in self.dialled if e == self.joiner["endpoint"]]
        self.assertTrue(all(c.closed for c in joins))

    async def test_a_name_cannot_join_as_itself(self):
        for name in (JOINER, ".some-alias"):
            with self.assertRaises(TypeError):
                await swarm.admit(self.carrier, name, "user-token")


class TestIntroduce(Dialling, unittest.IsolatedAsyncioTestCase):
    node = {"endpoint": "unix:/tmp/node.sock", "token": "node-token", "identity": JOINER}

    async def test_the_user_asks_the_node_and_the_ack_ends_the_call(self):
        with self.connecting([envelope("ack", None)]):
            await swarm.introduce(self.node, "user-token", CARRIER, timeout=5)
        (endpoint, token, client), = self.dialled
        self.assertEqual((endpoint, token), (self.node["endpoint"], "user-token"))
        self.assertEqual(client.calls, [f"user.introduce?identity={CARRIER}&out=json"])
        self.assertEqual(client.streams[0].kw, {"raw": True, "timeout": 5})
        self.assertTrue(client.closed)

    async def test_a_target_routes_the_query_over_the_link(self):
        with self.connecting([envelope("ack", None)]):
            await swarm.introduce(self.node, self.node["token"], CARRIER, target=JOINER, timeout=5)
        client = self.dialled[0][2]
        self.assertEqual(client.calls, [f"user.introduce?identity={CARRIER}&out=json"])
        self.assertEqual(client.streams[0].kw, {"raw": True, "target": JOINER, "timeout": 5})

    async def test_a_refusal_raises_what_the_astral_py_client_raised(self):
        with self.connecting([envelope("error_message", "cannot introduce to self")]):
            with self.assertRaises(RemoteError) as caught:
                await swarm.introduce(self.node, "user-token", JOINER)
        e = caught.exception
        self.assertIsInstance(e, AstralError)
        self.assertEqual(e.message, "cannot introduce to self")
        self.assertIn(f"user.introduce?identity={JOINER}", str(e))
        self.assertTrue(self.dialled[0][2].closed)


class TestAdopt(Dialling, unittest.IsolatedAsyncioTestCase):
    async def test_the_user_calls_user_adopt_on_the_carrier_and_gets_the_membership(self):
        with self.connecting(lambda qs: [envelope("mod.auth.signed_contract", SIGNED)]):
            signed = await swarm.adopt(self.carrier, "user-token", self.joiner, "manage_swarm,manage_user_data")
        self.assertEqual(signed, SIGNED)
        (endpoint, token, c), = self.dialled
        self.assertEqual((endpoint, token), (self.carrier["endpoint"], "user-token"))
        self.assertEqual(c.calls, [f"user.adopt?node={JOINER}&powers=manage_swarm,manage_user_data&out=json"])
        self.assertTrue(c.closed)

    async def test_the_membership_comes_alone_unless_the_caller_names_powers(self):
        with self.connecting(lambda qs: [envelope("mod.auth.signed_contract", SIGNED)]):
            await swarm.adopt(self.carrier, "user-token", self.joiner)
        self.assertEqual(self.dialled[0][2].calls, [f"user.adopt?node={JOINER}&powers=&out=json"])

    async def test_a_refusal_raises_what_the_astral_py_client_raised(self):
        with self.connecting(lambda qs: [envelope("error_message", "node is already a swarm member")]):
            with self.assertRaises(RemoteError) as caught:
                await swarm.adopt(self.carrier, "user-token", self.joiner)
        e = caught.exception
        self.assertIsInstance(e, AstralError)
        self.assertEqual(e.message, "node is already a swarm member")
        self.assertIn(f"user.adopt?node={JOINER}&powers=", str(e))
        self.assertTrue(self.dialled[0][2].closed)

    async def test_a_call_that_outlasts_the_timeout_raises_and_leaves(self):
        with self.connecting(lambda qs: None):
            with self.assertRaises(TimeoutError) as caught:
                await swarm.adopt(self.carrier, "user-token", self.joiner, timeout=0.05)
        self.assertIn(CARRIER, str(caught.exception))
        self.assertIn(JOINER, str(caught.exception))
        self.assertTrue(self.dialled[0][2].closed)

    async def test_a_timeout_of_the_connection_is_not_reported_as_an_unanswered_call(self):
        async def connect(endpoint, token=None):
            raise TimeoutError("dial timed out")

        with mock.patch.object(swarm.astral, "connect", connect):
            with self.assertRaises(TimeoutError) as caught:
                await swarm.adopt(self.carrier, "user-token", self.joiner, timeout=30.0)
        self.assertEqual(str(caught.exception), "dial timed out")


class TestLink(unittest.IsolatedAsyncioTestCase):
    async def test_each_node_learns_the_other_endpoint_with_its_own_token(self):
        learned = []

        class Nodes:
            def __init__(self, token):
                self.token = token

            async def add_endpoint(self, identity, endpoint, **kw):
                learned.append((self.token, identity, endpoint, kw))

        class Client:
            def __init__(self, token):
                self.nodes = Nodes(token)

            async def __aenter__(self):
                return self

            async def __aexit__(self, *exc):
                return False

        async def connect(endpoint, token=None):
            return Client(token)

        x = {"endpoint": "unix:/tmp/x.sock", "token": "x-token", "identity": NODE, "lan_endpoint": "tcp:1.1.1.1:1"}
        y = {"endpoint": "unix:/tmp/y.sock", "token": "y-token", "identity": "03" + "cd" * 32,
             "lan_endpoint": "tcp:2.2.2.2:2"}
        with mock.patch.object(swarm.astral, "connect", connect):
            await swarm.link(x, y)
        self.assertEqual(learned, [("x-token", y["identity"], "tcp:2.2.2.2:2", {"experimental": True}),
                                   ("y-token", x["identity"], "tcp:1.1.1.1:1", {"experimental": True})])


class TestAwaitHost(unittest.IsolatedAsyncioTestCase):
    peer = {"endpoint": "unix:/tmp/peer.sock", "token": "peer-token", "identity": CARRIER}
    app, host, other = "03" + "33" * 32, JOINER, "02" + "44" * 32

    def answering(self, *answers):
        """Each apphost.hosts read gets the next of `answers`, and the last one
        once they run out."""
        self.dialled, queue = [], list(answers)

        def script(qs):
            return queue.pop(0) if len(queue) > 1 else queue[0]

        async def connect(endpoint, token=None):
            self.dialled.append((endpoint, token, FakeClient(script)))
            return self.dialled[-1][2]

        return mock.patch.object(swarm.astral, "connect", connect)

    def named(self, *hosts) -> list:
        return [envelope("identity", h) for h in hosts] + [envelope("eos", None)]

    async def test_returns_once_the_peer_names_the_host(self):
        with self.answering([envelope("error_message", "not permitted")], self.named(self.other),
                            self.named(self.other, self.host)), \
                mock.patch.object(swarm, "HOST_POLL", 0):
            await swarm.await_host(self.peer, self.app, self.host)
        self.assertEqual(len(self.dialled), 3)
        for endpoint, token, c in self.dialled:
            self.assertEqual((endpoint, token), (self.peer["endpoint"], "peer-token"))
            self.assertEqual(c.calls, [f"apphost.hosts?app={self.app}&out=json"])
            self.assertTrue(c.closed)

    async def test_raises_at_the_deadline_naming_what_the_peer_named(self):
        loop = asyncio.get_running_loop()
        with self.answering(self.named(self.other)), mock.patch.object(swarm, "HOST_POLL", 0.01):
            start = loop.time()
            with self.assertRaises(TimeoutError) as caught:
                await swarm.await_host(self.peer, self.app, self.host, timeout=0.05)
        self.assertGreaterEqual(loop.time() - start, 0.05)
        self.assertIn(self.other, str(caught.exception))
        self.assertIn(self.host, str(caught.exception))


if __name__ == "__main__":
    unittest.main()
