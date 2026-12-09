"""lib/joinreq: the join requests a node lists, the User's answer, and a join
that a client leaves."""
import asyncio
import json
import unittest
from unittest import mock

from lib import jsonops, joinreq

USER = "03" + "aa" * 32
JOINER = "02" + "bb" * 32
OTHER = "02" + "cc" * 32
CARRIER = "03" + "dd" * 32
REQ1, REQ2, REQ3 = ("data1" + c * 4 for c in "xyz")


def envelope(type_: str, obj) -> dict:
    return {"Type": type_, "Object": obj}


def join_request(joiner: str) -> dict:
    return envelope(joinreq.JOIN_REQUEST, {"JoinRequest": {
        "Joiner": joiner, "Carrier": CARRIER, "Tier": "member"}, "CarrierSig": {}})


def listing(*requests) -> list:
    """What user.swarm_requests sends: id, status and request, then eos."""
    docs = []
    for id_, status, request in requests:
        docs += [envelope("object_id.sha256", id_), envelope("mod.user.request_status", status), request]
    return docs + [jsonops.EOS]


def contract(issuer: str, subject: str) -> dict:
    return envelope(joinreq.CONTRACT, {"Contract": {"Issuer": issuer, "Subject": subject}})


class FakeStream:
    def __init__(self, reply):
        self.reply = reply

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        return False

    async def send_bytes(self, data: bytes):
        raise AssertionError("these ops read no input")

    async def read_bytes(self) -> bytes:
        if self.reply is None:
            await asyncio.sleep(3600)
        return b"".join((json.dumps(d) + "\n").encode() for d in self.reply)


class FakeClient:
    """Answers each query with `script(qs)`, a list of envelopes, or with
    nothing for ever when it returns None; records the queries."""

    def __init__(self, script):
        self.script, self.calls, self.closed = script, [], False

    def stream(self, qs: str, **kw):
        self.calls.append(qs)
        return FakeStream(self.script(qs))

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        self.closed = True
        return False


def connecting(c, dialled=None):
    async def connect(endpoint, token=None):
        if dialled is not None:
            dialled.append((endpoint, token))
        return c
    return mock.patch.object(joinreq.astral, "connect", connect)


NODE = {"endpoint": "unix:/tmp/a.sock", "token": "node-token", "identity": CARRIER}


class TestJoinRequests(unittest.IsolatedAsyncioTestCase):
    async def test_only_the_join_requests_of_the_joiner_are_listed_with_their_status(self):
        other_kind = envelope("mod.user.signed_contract_request", {"ContractRequest": {"Subject": JOINER}})
        c = FakeClient(lambda qs: listing((REQ1, "open", join_request(JOINER)),
                                          (REQ2, "open", join_request(OTHER)),
                                          (REQ3, "open", other_kind),
                                          ("data1w", "fulfilled", join_request(JOINER))))
        self.assertEqual(await joinreq.join_requests(c, JOINER),
                         [(REQ1, "open"), ("data1w", "fulfilled")])
        self.assertEqual(c.calls, ["user.swarm_requests?out=json"])

    async def test_a_node_that_lists_nothing_lists_no_request(self):
        self.assertEqual(await joinreq.join_requests(FakeClient(lambda qs: listing()), JOINER), [])


class TestEntries(unittest.IsolatedAsyncioTestCase):
    @staticmethod
    def holding(entries: dict) -> FakeClient:
        def script(qs):
            if qs.startswith("user.follow_swarm_state"):
                return [envelope("object_id.sha256", i) for i in entries] + [jsonops.EOS]
            return [entries[qs.split("id=")[1].split("&")[0]]]
        return FakeClient(script)

    async def test_only_the_contracts_the_user_signed_for_the_subject_count(self):
        c = self.holding({REQ1: contract(USER, JOINER), REQ2: contract(USER, OTHER),
                          REQ3: contract(OTHER, JOINER),
                          "data1w": envelope(joinreq.SIGNATURE, {"Signer": JOINER})})
        self.assertEqual(await joinreq.memberships(c, JOINER, USER),
                         [{"Contract": {"Issuer": USER, "Subject": JOINER}}])

    async def test_only_the_signatures_of_the_signer_count(self):
        mine, theirs = {"ProposalID": REQ1, "Signer": JOINER}, {"ProposalID": REQ1, "Signer": USER}
        c = self.holding({REQ1: envelope(joinreq.SIGNATURE, mine), REQ2: envelope(joinreq.SIGNATURE, theirs),
                          REQ3: contract(USER, JOINER)})
        self.assertEqual(await joinreq.signatures(c, JOINER), [mine])

    async def test_only_the_declines_of_the_request_count(self):
        mine = {"Decline": {"Issuer": CARRIER, "RequestID": REQ1}, "IssuerSig": {}}
        c = self.holding({REQ1: envelope(joinreq.DECLINE, mine),
                          REQ2: envelope(joinreq.DECLINE, {"Decline": {"Issuer": CARRIER, "RequestID": REQ2}}),
                          REQ3: contract(USER, JOINER)})
        self.assertEqual(await joinreq.declines(c, REQ1), [mine])
        self.assertEqual(await joinreq.declines(c, REQ3), [])

    async def test_an_entry_the_node_cannot_read_is_skipped(self):
        c = self.holding({REQ1: envelope("error_message", "swarm state entry not found"),
                          REQ2: contract(USER, JOINER)})
        self.assertEqual(len(await joinreq.entries(c)), 1)


class TestAnswerJoin(unittest.IsolatedAsyncioTestCase):
    async def test_the_answer_waits_until_the_request_can_take_it(self):
        refusals = [envelope("error_message", "no proposal of the membership that answers the join request"),
                    envelope("error_message", "joiner has not signed its membership")]
        signature = envelope("mod.user.contract_signature", {"Signer": USER})

        def script(qs):
            if qs.startswith("user.swarm_requests"):
                return listing((REQ1, "fulfilled", join_request(JOINER)), (REQ2, "open", join_request(JOINER)))
            return [refusals.pop(0)] if refusals else [signature]

        c, dialled = FakeClient(script), []
        with connecting(c, dialled), mock.patch.object(joinreq, "POLL", 0):
            answer = await joinreq.answer_join(NODE, "user-token", JOINER)
        self.assertEqual(answer, {"Signer": USER})
        self.assertEqual(dialled, [("unix:/tmp/a.sock", "user-token")])
        answers = [qs for qs in c.calls if qs.startswith("user.answer_request")]
        self.assertEqual(answers, [f"user.answer_request?id={REQ2}&answer=approve&out=json"] * 3,
                         "only the open request is answered")
        self.assertTrue(c.closed)

    async def test_a_decline_names_its_answer(self):
        c = FakeClient(lambda qs: listing((REQ1, "open", join_request(JOINER)))
                       if qs.startswith("user.swarm_requests") else [envelope("mod.user.signed_decline", {})])
        with connecting(c):
            await joinreq.answer_join(NODE, "t", JOINER, "decline")
        self.assertIn(f"user.answer_request?id={REQ1}&answer=decline&out=json", c.calls)

    async def test_any_other_refusal_is_raised(self):
        c = FakeClient(lambda qs: listing((REQ1, "open", join_request(JOINER)))
                       if qs.startswith("user.swarm_requests") else [envelope("error_message", "no power")])
        with connecting(c), self.assertRaises(jsonops.OpError) as caught:
            await joinreq.answer_join(NODE, "t", JOINER)
        self.assertEqual(str(caught.exception), "no power")
        self.assertTrue(c.closed)

    async def test_no_request_to_answer_within_the_window_is_a_timeout(self):
        c = FakeClient(lambda qs: listing((REQ1, "expired", join_request(JOINER))))
        with connecting(c), mock.patch.object(joinreq, "POLL", 0), self.assertRaises(TimeoutError):
            await joinreq.answer_join(NODE, "t", JOINER, window=0.05)


class TestJoinUntil(unittest.IsolatedAsyncioTestCase):
    async def test_a_call_that_ends_in_time_answers_the_membership(self):
        membership = {"Contract": {"Issuer": USER, "Subject": JOINER}}
        c = FakeClient(lambda qs: [envelope(joinreq.CONTRACT, membership)])
        with connecting(c):
            got = await joinreq.join_until({**NODE, "identity": JOINER}, NODE, 5, "trusted")
        self.assertEqual(got, membership)
        self.assertEqual(c.calls, [f"user.join?node={CARRIER}&tier=trusted&out=json"])

    async def test_a_call_that_still_waits_is_left_and_the_connection_closed(self):
        c = FakeClient(lambda qs: None)
        with connecting(c):
            got = await joinreq.join_until({**NODE, "identity": JOINER}, NODE, 0.05)
        self.assertIsNone(got)
        self.assertTrue(c.closed)

    async def test_admit_answers_while_the_join_waits(self):
        membership = {"Contract": {"Issuer": USER, "Subject": JOINER}}

        def script(qs):
            if qs.startswith("user.swarm_requests"):
                return listing((REQ1, "open", join_request(JOINER)))
            if qs.startswith("user.answer_request"):
                return [envelope("mod.user.contract_signature", {})]
            return [envelope(joinreq.CONTRACT, membership)]

        with connecting(FakeClient(script)):
            got = await joinreq.admit(NODE, "user-token", {**NODE, "identity": JOINER}, 5)
        self.assertEqual(got, membership)

    async def test_admit_joins_through_a_carrier_and_answers_on_the_key(self):
        # why: a member without the User's key carries the join, and its request
        # reaches the key node through the sync.
        key = {**NODE, "endpoint": "unix:/tmp/key.sock", "token": "key-token"}
        carrier = {**NODE, "endpoint": "unix:/tmp/carrier.sock", "identity": OTHER}
        membership = {"Contract": {"Issuer": USER, "Subject": JOINER}}

        def script(qs):
            if qs.startswith("user.swarm_requests"):
                return listing((REQ1, "open", join_request(JOINER)))
            if qs.startswith("user.answer_request"):
                return [envelope("mod.user.contract_signature", {})]
            return [envelope(joinreq.CONTRACT, membership)]

        c, dialled = FakeClient(script), []
        with connecting(c, dialled):
            got = await joinreq.admit(key, "user-token", {**NODE, "identity": JOINER}, 5, carrier=carrier)
        self.assertEqual(got, membership)
        self.assertIn(f"user.join?node={OTHER}&tier=member&out=json", c.calls)
        self.assertIn((key["endpoint"], "user-token"), dialled)
        self.assertNotIn((carrier["endpoint"], "user-token"), dialled)

    async def test_admit_fails_when_the_join_never_ends(self):
        def script(qs):
            if qs.startswith("user.swarm_requests"):
                return listing((REQ1, "open", join_request(JOINER)))
            return [envelope("mod.user.contract_signature", {})] if qs.startswith("user.answer") else None

        with connecting(FakeClient(script)), self.assertRaises(TimeoutError):
            await joinreq.admit(NODE, "t", {**NODE, "identity": JOINER}, 0.05)

    async def test_admit_stops_answering_when_the_join_is_refused(self):
        # why: an answer that goes on polling after the join failed would
        # approve the next request the joiner files.
        def script(qs):
            if qs.startswith("user.join"):
                return [envelope("error_message", "join request declined")]
            return listing()

        with connecting(FakeClient(script)), mock.patch.object(joinreq, "POLL", 0.01):
            with self.assertRaises(jsonops.OpError) as caught:
                await joinreq.admit(NODE, "t", {**NODE, "identity": JOINER}, 5)
            self.assertEqual(str(caught.exception), "join request declined")
            self.assertEqual(len(asyncio.all_tasks()), 1, "the answer is still running")

    async def test_admit_leaves_the_join_when_the_answer_is_refused(self):
        def script(qs):
            if qs.startswith("user.swarm_requests"):
                return listing((REQ1, "open", join_request(JOINER)))
            return [envelope("error_message", "no power")] if qs.startswith("user.answer") else None

        c = FakeClient(script)
        with connecting(c), mock.patch.object(joinreq, "POLL", 0):
            with self.assertRaises(jsonops.OpError) as caught:
                await joinreq.admit(NODE, "t", {**NODE, "identity": JOINER}, 5)
            self.assertEqual(str(caught.exception), "no power")
            self.assertEqual(len(asyncio.all_tasks()), 1, "the join is still waiting")
        self.assertTrue(c.closed)


if __name__ == "__main__":
    unittest.main()
