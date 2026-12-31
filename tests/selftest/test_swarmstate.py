"""lib/swarmstate: the queries the reader sends, and what it answers."""
import unittest

from astral.errors import QueryRejected

from lib import jsonops, swarmstate
from selftest.fakes import FakeClient, envelope, listing

USER = "02" + "ab" * 32
NODE = "03" + "cd" * 32
BAN = {"Issuer": USER, "Subject": NODE, "ExpelledAt": "2026-12-09T00:00:00Z",
       "RequestID": None}
REQ = {"FiledBy": NODE, "Subject": USER, "FiledAt": "2026-12-09T00:00:00Z",
       "Timeout": "2026-12-09T01:00:00Z"}
SIGNED_REQ = {"ExpelRequest": REQ, "FiledBySig": "sig"}
LIST = "user.follow_swarm_state?out=json"


def envelopes(*docs) -> list:
    return [envelope(t, o) for t, o in docs]


def read(id_: str) -> str:
    return f"objects.load?id={id_}&out=json"


def ref(id_: str) -> tuple:
    return ("mod.user.swarm_state_ref", {"ID": id_, "Kind": "kind"})


def answering(replies: dict) -> FakeClient:
    """Answers each query with the reply mapped to it; no other query."""
    return FakeClient(lambda qs: replies[qs])


class TestEntries(unittest.IsolatedAsyncioTestCase):
    async def test_every_entry_is_answered_by_its_id_as_the_envelope_read(self):
        contract = {"Contract": {"Issuer": USER}}
        c = answering({
            LIST: envelopes(ref("id-contract"),
                            ref("id-ban"),
                            ("eos", None)),
            read("id-contract"): envelopes(
                ("mod.auth.signed_contract", contract)),
            read("id-ban"): envelopes(
                (swarmstate.EXPULSION, {"Expulsion": BAN, "IssuerSig": "sig"})),
        })
        self.assertEqual(await swarmstate.entries(c), {
            "id-contract": {"Type": "mod.auth.signed_contract",
                            "Object": contract},
            "id-ban": {"Type": swarmstate.EXPULSION,
                       "Object": {"Expulsion": BAN, "IssuerSig": "sig"}}})
        self.assertEqual(c.sent(), [], "the reader sends no input")

    async def test_a_refused_read_raises(self):
        c = answering({
            LIST: envelopes(ref("gone"), ("eos", None)),
            read("gone"): envelopes(("error_message", "not found")),
        })
        with self.assertRaises(jsonops.OpError):
            await swarmstate.entries(c)

    async def test_the_keywords_go_to_the_listing_and_to_every_read(self):
        c = answering({
            LIST: envelopes(ref("id-ban"), ("eos", None)),
            read("id-ban"): envelopes(
                (swarmstate.EXPULSION, {"Expulsion": BAN, "IssuerSig": "sig"})),
        })
        await swarmstate.entries(c, timeout=30)
        self.assertEqual(c.calls, [LIST, read("id-ban")])
        self.assertEqual([s.kw for s in c.streams],
                         [{"raw": True, "timeout": 30}] * 2)


class TestEntry(unittest.IsolatedAsyncioTestCase):
    async def test_the_envelope_of_the_op_is_answered_and_the_keywords_reach_the_stream(self):
        contract = envelope("mod.auth.signed_contract", {"Contract": {"Issuer": USER}})
        c = answering({"user.read_swarm_state_entry?id=id-contract&out=json": [contract]})
        self.assertEqual(await swarmstate.entry(c, "id-contract", target=NODE), contract)
        self.assertEqual(c.streams[0].kw, {"raw": True, "target": NODE})

    async def test_a_refusal_is_answered_as_its_envelope(self):
        refusal = envelope("error_message", "not permitted")
        c = answering({"user.read_swarm_state_entry?id=x&out=json": [refusal]})
        self.assertEqual(await swarmstate.entry(c, "x"), refusal)

    async def test_an_empty_answer_raises(self):
        c = answering({"user.read_swarm_state_entry?id=x&out=json": []})
        with self.assertRaises(jsonops.OpError):
            await swarmstate.entry(c, "x")


class TestReadEntry(unittest.IsolatedAsyncioTestCase):
    READ = "user.read_swarm_state_entry?id=x&out=json"

    async def test_an_entry_is_allowed_with_its_envelope(self):
        ban = envelope(swarmstate.EXPULSION, {"Expulsion": BAN, "IssuerSig": "sig"})
        self.assertEqual(await swarmstate.read_entry(answering({self.READ: [ban]}), "x"),
                         {"outcome": "allowed", "doc": ban})

    async def test_not_permitted_is_refused_and_another_error_is_an_error(self):
        for text, outcome in (("not permitted", "refused"),
                              ("swarm state entry not found", "error")):
            c = answering({self.READ: [envelope("error_message", text)]})
            self.assertEqual(await swarmstate.read_entry(c, "x"),
                             {"outcome": outcome, "detail": text})

    async def test_a_rejected_query_reads_as_one(self):
        def reply(qs):
            raise QueryRejected(1)
        got = await swarmstate.read_entry(FakeClient(reply), "x")
        self.assertEqual(got["outcome"], "rejected")


class TestFiledExpelRequests(unittest.IsolatedAsyncioTestCase):
    async def test_only_the_requests_of_the_filer_for_the_subject_are_answered(self):
        other = {**REQ, "Subject": NODE}
        c = answering({
            LIST: envelopes(ref("id-mine"),
                            ref("id-other-subject"),
                            ref("id-other-filer"),
                            ref("id-ban"),
                            ("eos", None)),
            read("id-mine"): envelopes((swarmstate.EXPEL_REQUEST, SIGNED_REQ)),
            read("id-other-subject"): envelopes(
                (swarmstate.EXPEL_REQUEST,
                 {"ExpelRequest": other, "FiledBySig": "sig"})),
            read("id-other-filer"): envelopes(
                (swarmstate.EXPEL_REQUEST,
                 {"ExpelRequest": {**REQ, "FiledBy": USER},
                  "FiledBySig": "sig"})),
            read("id-ban"): envelopes(
                (swarmstate.EXPULSION, {"Expulsion": BAN, "IssuerSig": "sig"})),
        })
        self.assertEqual(
            await swarmstate.filed_expel_requests(c, NODE, USER),
            {"id-mine": SIGNED_REQ})

    async def test_an_empty_set_holds_none(self):
        c = answering({LIST: envelopes(("eos", None))})
        self.assertEqual(
            await swarmstate.filed_expel_requests(c, NODE, USER), {})


class TestExpulsions(unittest.IsolatedAsyncioTestCase):
    async def test_only_the_expulsions_are_answered_by_their_entry_ids(self):
        c = answering({
            LIST: envelopes(ref("id-contract"),
                            ref("id-ban"),
                            ("eos", None)),
            read("id-contract"): envelopes(
                ("mod.auth.signed_contract", {"Contract": {"Issuer": USER}})),
            read("id-ban"): envelopes(
                (swarmstate.EXPULSION, {"Expulsion": BAN, "IssuerSig": "sig"})),
        })
        self.assertEqual(await swarmstate.expulsions(c), {"id-ban": BAN})
        self.assertEqual(c.calls, [LIST, read("id-contract"), read("id-ban")])

    async def test_an_empty_set_reads_no_entry(self):
        c = answering({LIST: envelopes(("eos", None))})
        self.assertEqual(await swarmstate.expulsions(c), {})
        self.assertEqual(c.calls, [LIST])

    async def test_a_refused_read_raises(self):
        c = answering({
            LIST: envelopes(ref("gone"), ("eos", None)),
            read("gone"): envelopes(
                ("error_message", "swarm state entry not found")),
        })
        with self.assertRaises(jsonops.OpError) as caught:
            await swarmstate.expulsions(c)
        self.assertIn("swarm state entry not found", str(caught.exception))

    async def test_a_refused_listing_raises(self):
        c = answering({LIST: envelopes(("error_message", "not permitted"))})
        with self.assertRaises(jsonops.OpError):
            await swarmstate.expulsions(c)


class TestRequests(unittest.IsolatedAsyncioTestCase):
    async def test_every_request_is_answered_with_its_id_status_and_envelope_in_order(self):
        join = envelope("mod.user.signed_join_request", {"JoinRequest": {}})
        expel = envelope(swarmstate.EXPEL_REQUEST, SIGNED_REQ)
        c = answering({swarmstate.REQUESTS: listing(("id-join", "open", join),
                                                    ("id-expel", "expired", expel))})
        self.assertEqual(await swarmstate.requests(c),
                         [("id-join", "open", join), ("id-expel", "expired", expel)])
        self.assertEqual(c.calls, [swarmstate.REQUESTS])
        self.assertEqual(c.sent(), [], "the reader sends no input")

    async def test_a_node_that_lists_nothing_lists_no_request(self):
        self.assertEqual(await swarmstate.requests(answering({swarmstate.REQUESTS: listing()})), [])

    async def test_the_keywords_go_to_the_query(self):
        c = answering({swarmstate.REQUESTS: listing()})
        await swarmstate.requests(c, timeout=30)
        self.assertEqual(c.streams[0].kw, {"raw": True, "timeout": 30})

    async def test_a_refused_listing_raises(self):
        c = answering({swarmstate.REQUESTS: envelopes(
            ("error_message", "not permitted"))})
        with self.assertRaises(jsonops.OpError):
            await swarmstate.requests(c)


class TestExpelRequests(unittest.IsolatedAsyncioTestCase):
    async def test_only_the_expel_requests_are_answered_with_their_status(self):
        c = answering({swarmstate.REQUESTS: envelopes(
            ("object_id.sha256", "id-contract-request"),
            ("mod.user.request_status", "open"),
            ("mod.user.signed_contract_request", {"ContractRequest": {}}),
            ("object_id.sha256", "id-expel"),
            ("mod.user.request_status", "fulfilled"),
            (swarmstate.EXPEL_REQUEST, {"ExpelRequest": REQ,
                                        "FiledBySig": "sig"}),
            ("eos", None))})
        self.assertEqual(await swarmstate.expel_requests(c),
                         {"id-expel": ("fulfilled", REQ)})
        self.assertEqual(c.calls, [swarmstate.REQUESTS])

    async def test_a_refused_listing_raises(self):
        c = answering({swarmstate.REQUESTS: envelopes(
            ("error_message", "not permitted"))})
        with self.assertRaises(jsonops.OpError):
            await swarmstate.expel_requests(c)


if __name__ == "__main__":
    unittest.main()
