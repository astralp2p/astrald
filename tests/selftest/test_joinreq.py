"""lib/joinreq: the join requests a node lists, the User's answer, and a join
that a client leaves."""
import asyncio
import re
import unittest
from pathlib import Path
from unittest import mock

from lib import jsonops, joinreq
from selftest.fakes import FakeClient, envelope, listing

USER = "03" + "aa" * 32
JOINER = "02" + "bb" * 32
OTHER = "02" + "cc" * 32
CARRIER = "03" + "dd" * 32
REQ1, REQ2, REQ3 = ("data1" + c * 4 for c in "xyz")


def join_request(joiner: str) -> dict:
    return envelope(joinreq.JOIN_REQUEST, {"JoinRequest": {
        "Joiner": joiner, "Carrier": CARRIER}, "CarrierSig": {}})


def contract(issuer: str, subject: str, action: str = joinreq.MEMBER) -> dict:
    return envelope(joinreq.CONTRACT, {"Contract": {"Issuer": issuer, "Subject": subject,
                                                    "Permits": [{"Action": action}]}})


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
                return [envelope("string16", f"{e['Type']}/{i}")
                        for i, e in entries.items()] + [jsonops.EOS]
            assert qs.startswith("objects.load?"), qs
            return [entries[qs.split("id=")[1].split("&")[0]]]
        return FakeClient(script)

    async def test_only_the_memberships_the_user_signed_for_the_subject_count(self):
        # why the management contract: a claim stores one beside the
        # Membership, from the User to the same node.
        c = self.holding({REQ1: contract(USER, JOINER), REQ2: contract(USER, OTHER),
                          REQ3: contract(OTHER, JOINER),
                          "data1v": contract(USER, JOINER, "mod.user.manage_swarm_action"),
                          "data1w": envelope(joinreq.SIGNATURE, {"Signer": JOINER})})
        self.assertEqual(await joinreq.memberships(c, JOINER, USER),
                         [{"Contract": {"Issuer": USER, "Subject": JOINER,
                                        "Permits": [{"Action": joinreq.MEMBER}]}}])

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

    async def test_an_entry_the_node_lists_but_cannot_read_raises(self):
        # why: an oracle that skipped it would pass while the node lists an
        # entry it does not serve.
        c = self.holding({REQ1: envelope("error_message", "object not found"),
                          REQ2: contract(USER, JOINER)})
        with self.assertRaisesRegex(jsonops.OpError, "object not found"):
            await joinreq.entries(c)
        with self.assertRaises(jsonops.OpError):
            await joinreq.memberships(c, JOINER, USER)


class TestNotYet(unittest.TestCase):
    # astrald mod/user/errors.go: the refusals user.IsNotYetAnswerable waits out.
    ERRORS = Path(__file__).resolve().parents[2] / "mod" / "user" / "errors.go"

    def refusal(self, name: str) -> str:
        m = re.search(rf'^var {name} = errors\.New\("([^"]*)"\)$', self.ERRORS.read_text(), re.M)
        self.assertIsNotNone(m, f"{self.ERRORS} declares no {name}")
        return m.group(1)

    def test_each_entry_starts_one_of_the_two_refusals_the_node_answers_too_early(self):
        texts = [self.refusal("ErrNoJoinProposal"), self.refusal("ErrJoinerNotSigned")]
        self.assertEqual(len(joinreq.NOT_YET), len(texts))
        for text, prefix in zip(texts, joinreq.NOT_YET):
            self.assertTrue(text.startswith(prefix), f"{text!r} does not start with {prefix!r}")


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
        self.assertEqual(c.sent(), [], "these ops read no input")
        self.assertTrue(c.closed)

    async def test_a_decline_names_its_answer(self):
        c = FakeClient(lambda qs: listing((REQ1, "open", join_request(JOINER)))
                       if qs.startswith("user.swarm_requests") else [envelope("mod.user.signed_decline", {})])
        with connecting(c):
            await joinreq.answer_join(NODE, "t", JOINER, "decline")
        self.assertIn(f"user.answer_request?id={REQ1}&answer=decline&out=json", c.calls)

    async def test_as_names_the_signer_of_the_answer(self):
        c = FakeClient(lambda qs: listing((REQ1, "open", join_request(JOINER)))
                       if qs.startswith("user.swarm_requests") else [envelope("mod.user.contract_signature", {})])
        with connecting(c):
            await joinreq.answer_join(NODE, "t", JOINER, as_="user")
        self.assertIn(f"user.answer_request?id={REQ1}&answer=approve&as=user&out=json", c.calls)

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
            got = await joinreq.join_until({**NODE, "identity": JOINER}, NODE, 5)
        self.assertEqual(got, membership)
        self.assertEqual(c.calls, [f"user.join?node={CARRIER}&out=json"])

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
        self.assertIn(f"user.join?node={OTHER}&out=json", c.calls)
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
