"""lib/swarm: the join and the answer `admit` sends, the endpoints `link` teaches,
and the user.adopt query `adopt` sends."""
import asyncio
import json
import re
import unittest
from pathlib import Path
from unittest import mock

from astral.errors import AstralError, RemoteError

from lib import joinreq, swarm

NODE = "02" + "ab" * 32
SIGNED = {"Contract": {"Issuer": "03" + "cd" * 32, "Subject": NODE},
          "IssuerSig": "sig1", "SubjectSig": "sig2"}


def envelope(type_: str, obj) -> bytes:
    return (json.dumps({"Type": type_, "Object": obj}) + "\n").encode()


class FakeStream:
    def __init__(self, reply: bytes | None):
        self.reply, self.sent = reply, []

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        return False

    async def send_bytes(self, data: bytes):
        self.sent.append(data)

    async def read_bytes(self) -> bytes:
        if self.reply is None:
            await asyncio.sleep(3600)
        return self.reply


class FakeClient:
    """Records each query and its keywords; answers every one with `reply`,
    or with `reply(qs)` when it is a function (None: nothing, for ever)."""

    def __init__(self, reply):
        self.reply, self.calls, self.streams, self.closed = reply, [], [], False

    def stream(self, qs: str, **kw):
        self.calls.append((qs, kw))
        self.streams.append(FakeStream(self.reply(qs) if callable(self.reply) else self.reply))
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


JOINER = "02" + "11" * 32
CARRIER = "03" + "22" * 32
REQUEST = "data1" + "x" * 4


def lines(*docs) -> bytes:
    return b"".join(envelope(d["Type"], d["Object"]) for d in docs)


def open_request() -> bytes:
    """What user.swarm_requests sends for one open join request of JOINER."""
    request = {"JoinRequest": {"Joiner": JOINER, "Carrier": CARRIER, "Tier": "member"}}
    return lines({"Type": "object_id.sha256", "Object": REQUEST},
                 {"Type": "mod.user.request_status", "Object": "open"},
                 {"Type": joinreq.JOIN_REQUEST, "Object": request},
                 {"Type": "eos", "Object": None})


class TestAdmit(unittest.IsolatedAsyncioTestCase):
    carrier = {"endpoint": "unix:/tmp/carrier.sock", "token": "carrier-token", "identity": CARRIER}
    joiner = {"endpoint": "unix:/tmp/joiner.sock", "token": "joiner-token", "identity": JOINER}

    def connecting(self, script):
        """Every connection is its own client over `script`; keeps (endpoint, token, client)."""
        self.dialled = []

        async def connect(endpoint, token=None):
            self.dialled.append((endpoint, token, FakeClient(script)))
            return self.dialled[-1][2]

        return mock.patch.object(swarm.astral, "connect", connect)

    def queries(self, endpoint: str) -> list:
        return [qs for e, _, c in self.dialled if e == endpoint for qs, _ in c.calls]

    async def test_the_joiner_joins_as_itself_and_the_user_answers_on_the_carrier(self):
        def script(qs):
            if qs.startswith("user.swarm_requests"):
                return open_request()
            if qs.startswith("user.answer_request"):
                return envelope("mod.user.contract_signature", {})
            return envelope("mod.auth.signed_contract", SIGNED)

        with self.connecting(script), mock.patch.object(joinreq, "POLL", 0):
            signed = await swarm.admit(self.carrier, self.joiner, "user-token", "trusted", timeout=30.0)
        self.assertEqual(signed, SIGNED)
        self.assertEqual(self.queries(self.joiner["endpoint"]),
                         [f"user.join?node={CARRIER}&tier=trusted&out=json"])
        self.assertEqual(self.queries(self.carrier["endpoint"]),
                         ["user.swarm_requests?out=json",
                          f"user.answer_request?id={REQUEST}&answer=approve&out=json"])
        self.assertEqual({(e, t) for e, t, _ in self.dialled},
                         {(self.joiner["endpoint"], "joiner-token"),
                          (self.carrier["endpoint"], "user-token")})
        self.assertTrue(all(c.closed for _, _, c in self.dialled))

    async def test_a_refusal_of_the_join_raises_what_the_astral_py_client_raised(self):
        def script(qs):
            if qs.startswith("user.join"):
                return envelope("error_message", "join request declined")
            return lines({"Type": "eos", "Object": None})

        with self.connecting(script), mock.patch.object(joinreq, "POLL", 0.01):
            with self.assertRaises(RemoteError) as caught:
                await swarm.admit(self.carrier, self.joiner, "user-token")
        e = caught.exception
        self.assertIsInstance(e, AstralError)
        self.assertEqual(e.message, "join request declined")
        self.assertIn(f"user.join?node={CARRIER}&tier=member", str(e))

    async def test_a_refusal_of_the_answer_raises_and_the_join_is_left(self):
        def script(qs):
            if qs.startswith("user.swarm_requests"):
                return open_request()
            if qs.startswith("user.answer_request"):
                return envelope("error_message", "not permitted")
            return None

        with self.connecting(script), mock.patch.object(joinreq, "POLL", 0):
            with self.assertRaises(RemoteError) as caught:
                await swarm.admit(self.carrier, self.joiner, self.carrier["token"])
        self.assertEqual(caught.exception.message, "not permitted")
        joins = [c for e, _, c in self.dialled if e == self.joiner["endpoint"]]
        self.assertTrue(all(c.closed for c in joins))

    async def test_a_name_cannot_join_as_itself(self):
        for name in (JOINER, ".some-alias"):
            with self.assertRaises(TypeError):
                await swarm.admit(self.carrier, name, "user-token")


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

    def test_no_nearby_scenario_names_a_removed_membership_op(self):
        # why: the nearby scenarios run only in the VM lab, which no local run
        # reaches, so a call to an op the node dropped would turn red only
        # there. The three that join have the User answer instead.
        removed = re.compile(r"user\.(adopt|request_membership|accept_membership"
                             r"|accept_contract|new_node_contract)\b")
        e2e = Path(__file__).resolve().parents[1] / "e2e"
        named = [f"{path.relative_to(e2e)}:{n}"
                 for path in sorted(e2e.glob("nearby-*/*")) if path.is_file()
                 for n, line in enumerate(path.read_text().splitlines(), 1)
                 if removed.search(line)]
        self.assertEqual(named, [])


if __name__ == "__main__":
    unittest.main()
