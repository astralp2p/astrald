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
        "Joiner": joiner, "Carrier": CARRIER, "Powers": ""}, "CarrierSig": {}})


def contract(issuer: str, subject: str, action: str = joinreq.MEMBER) -> dict:
    return envelope(joinreq.CONTRACT, {"Contract": {
        "Issuer": issuer, "Subject": subject, "Clauses": [{"Type": action}]}})


def proposal(issuer: str, request: str, carrier: str = CARRIER) -> dict:
    return envelope(joinreq.PROPOSAL, {"ContractProposal": {
        "Contract": {"Issuer": issuer, "Subject": JOINER, "RequestID": request},
        "ProposedBy": carrier}, "ProposedBySig": {}})


def holding(entries: dict, other=lambda qs: None):
    """A script of a node whose SwarmState holds `entries` (entry ID ->
    envelope); `other` answers every other query."""
    def script(qs):
        if qs.startswith("user.follow_swarm_state"):
            return [envelope("mod.user.swarm_state_ref", {"ID": i, "Kind": entries[i]["Type"]})
                    for i in entries] + [jsonops.EOS]
        if qs.startswith("objects.load"):
            return [entries[qs.split("id=")[1].split("&")[0]]]
        return other(qs)
    return script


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
        return FakeClient(holding(entries))

    async def test_only_the_contracts_the_user_signed_for_the_subject_count(self):
        c = self.holding({REQ1: contract(USER, JOINER), REQ2: contract(USER, OTHER),
                          REQ3: contract(OTHER, JOINER),
                          "data1w": envelope(joinreq.SIGNATURE, {"Signer": JOINER})})
        self.assertEqual(await joinreq.contracts(c, JOINER, USER),
                         [contract(USER, JOINER)["Object"]])

    async def test_a_membership_is_a_contract_with_the_member_role(self):
        power = "mod.user.swarm_manager_role"
        c = self.holding({REQ1: contract(USER, JOINER), REQ2: contract(USER, JOINER, power)})
        self.assertEqual(len(await joinreq.contracts(c, JOINER, USER)), 2)
        self.assertEqual(await joinreq.memberships(c, JOINER, USER), [contract(USER, JOINER)["Object"]])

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
        c = self.holding({REQ1: envelope("error_message", "swarm state entry not found"),
                          REQ2: contract(USER, JOINER)})
        with self.assertRaisesRegex(jsonops.OpError, "swarm state entry not found"):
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


class TestProposal(unittest.IsolatedAsyncioTestCase):
    async def test_the_proposal_of_the_request_is_found_by_its_request_id(self):
        mine = proposal(USER, REQ1)
        c = FakeClient(holding({"data1p": proposal(USER, REQ2), "data1q": mine, REQ1: join_request(JOINER)}))
        self.assertEqual(await joinreq.proposal(c, REQ1), mine["Object"])
        self.assertIsNone(await joinreq.proposal(c, REQ3))

    def test_the_signer_is_the_issuer_the_proposal_names(self):
        self.assertEqual(joinreq.signer(NODE, proposal(USER, REQ1)["Object"]), "user")
        self.assertEqual(joinreq.signer(NODE, proposal(CARRIER, REQ1)["Object"]), "node")

    def test_a_carrier_other_than_the_key_node_that_issues_the_membership_raises(self):
        # why: only that carrier answers the join, as itself, so an answer on
        # the key node would wait out its window.
        with self.assertRaisesRegex(RuntimeError, f"carrier {OTHER} issues"):
            joinreq.signer(NODE, proposal(OTHER, REQ1, carrier=OTHER)["Object"])


def answering(requests: list, entries: dict, answer):
    """A node that lists `requests` (`(id, status)` of join requests of
    JOINER), holds `entries` and answers user.answer_request with `answer(qs)`."""
    def other(qs):
        if qs.startswith("user.swarm_requests"):
            return listing(*((id_, status, join_request(JOINER)) for id_, status in requests))
        return answer(qs)
    return holding(entries, other)


class TestAnswerJoin(unittest.IsolatedAsyncioTestCase):
    async def test_the_answer_waits_until_the_request_can_take_it(self):
        refusals = [envelope("error_message", "no proposal of the membership that answers the join request"),
                    envelope("error_message", "joiner has not signed its membership")]
        signature = envelope("mod.user.contract_signature", {"Signer": USER})
        script = answering([(REQ1, "fulfilled"), (REQ2, "open")], {"data1p": proposal(USER, REQ2)},
                           lambda qs: [refusals.pop(0)] if refusals else [signature])

        c, dialled = FakeClient(script), []
        with connecting(c, dialled), mock.patch.object(joinreq, "POLL", 0):
            answer = await joinreq.answer_join(NODE, "user-token", JOINER)
        self.assertEqual(answer, {"Signer": USER})
        self.assertEqual(dialled, [("unix:/tmp/a.sock", "user-token")])
        answers = [qs for qs in c.calls if qs.startswith("user.answer_request")]
        self.assertEqual(answers, [f"user.answer_request?id={REQ2}&answer=approve&as=user&out=json"] * 3,
                         "only the open request is answered")
        self.assertEqual(c.sent(), [], "these ops read no input")
        self.assertTrue(c.closed)

    async def test_a_membership_the_key_node_issues_is_approved_as_the_node(self):
        # why: the key node holds the manager role, so it issues the membership
        # of a join it carries for no power, and the User finds no proposal.
        c = FakeClient(answering([(REQ1, "open")], {"data1p": proposal(CARRIER, REQ1)},
                                 lambda qs: [envelope("mod.user.contract_signature", {"Signer": CARRIER})]))
        with connecting(c):
            answer = await joinreq.answer_join(NODE, "user-token", JOINER)
        self.assertEqual(answer, {"Signer": CARRIER})
        self.assertEqual([qs for qs in c.calls if qs.startswith("user.answer_request")],
                         [f"user.answer_request?id={REQ1}&answer=approve&as=node&out=json"])

    async def test_a_signer_the_caller_names_answers_without_the_proposal(self):
        c = FakeClient(answering([(REQ1, "open")], {}, lambda qs: [envelope("error_message", "no power")]))
        with connecting(c), self.assertRaisesRegex(jsonops.OpError, "no power"):
            await joinreq.answer_join(NODE, "t", JOINER, as_="node")
        self.assertEqual([qs for qs in c.calls if not qs.startswith("user.swarm_requests")],
                         [f"user.answer_request?id={REQ1}&answer=approve&as=node&out=json"])

    async def test_no_approval_is_tried_before_the_set_holds_the_proposal(self):
        entries, listed = {}, []
        node = answering([(REQ1, "open")], entries,
                         lambda qs: [envelope("mod.user.contract_signature", {"Signer": USER})])

        def script(qs):
            if qs.startswith("user.swarm_requests"):
                listed.append(qs)
                if len(listed) == 3:
                    entries["data1p"] = proposal(USER, REQ1)
            return node(qs)

        c = FakeClient(script)
        with connecting(c), mock.patch.object(joinreq, "POLL", 0):
            await joinreq.answer_join(NODE, "t", JOINER)
        self.assertEqual(len(listed), 3)
        self.assertEqual([qs for qs in c.calls if qs.startswith("user.answer_request")],
                         [f"user.answer_request?id={REQ1}&answer=approve&as=user&out=json"])

    async def test_a_decline_names_its_answer_and_is_the_users(self):
        # why no proposal: a decline needs none.
        c = FakeClient(answering([(REQ1, "open")], {}, lambda qs: [envelope("mod.user.signed_decline", {})]))
        with connecting(c):
            await joinreq.answer_join(NODE, "t", JOINER, "decline")
        self.assertIn(f"user.answer_request?id={REQ1}&answer=decline&as=user&out=json", c.calls)

    async def test_any_other_refusal_is_raised(self):
        c = FakeClient(answering([(REQ1, "open")], {"data1p": proposal(USER, REQ1)},
                                 lambda qs: [envelope("error_message", "no power")]))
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
            got = await joinreq.join_until({**NODE, "identity": JOINER}, NODE, 5, "manage_user_data")
        self.assertEqual(got, membership)
        self.assertEqual(c.calls, [f"user.join?node={CARRIER}&powers=manage_user_data&out=json"])

    async def test_a_call_that_still_waits_is_left_and_the_connection_closed(self):
        c = FakeClient(lambda qs: None)
        with connecting(c):
            got = await joinreq.join_until({**NODE, "identity": JOINER}, NODE, 0.05)
        self.assertIsNone(got)
        self.assertTrue(c.closed)

    async def test_admit_answers_while_the_join_waits(self):
        membership = {"Contract": {"Issuer": USER, "Subject": JOINER}}

        def other(qs):
            if qs.startswith("user.answer_request"):
                return [envelope("mod.user.contract_signature", {})]
            return [envelope(joinreq.CONTRACT, membership)]

        script = answering([(REQ1, "open")], {"data1p": proposal(USER, REQ1)}, other)
        with connecting(FakeClient(script)):
            got = await joinreq.admit(NODE, "user-token", {**NODE, "identity": JOINER}, 5)
        self.assertEqual(got, membership)

    async def test_admit_joins_through_a_carrier_and_answers_on_the_key(self):
        # why: a member without the User's key carries the join, and its request
        # reaches the key node through the sync.
        key = {**NODE, "endpoint": "unix:/tmp/key.sock", "token": "key-token"}
        carrier = {**NODE, "endpoint": "unix:/tmp/carrier.sock", "identity": OTHER}
        membership = {"Contract": {"Issuer": USER, "Subject": JOINER}}

        def other(qs):
            if qs.startswith("user.answer_request"):
                return [envelope("mod.user.contract_signature", {})]
            return [envelope(joinreq.CONTRACT, membership)]

        script = answering([(REQ1, "open")], {"data1p": proposal(USER, REQ1, carrier=OTHER)}, other)
        c, dialled = FakeClient(script), []
        with connecting(c, dialled):
            got = await joinreq.admit(key, "user-token", {**NODE, "identity": JOINER}, 5, carrier=carrier)
        self.assertEqual(got, membership)
        self.assertIn(f"user.join?node={OTHER}&powers=&out=json", c.calls)
        self.assertIn((key["endpoint"], "user-token"), dialled)
        self.assertNotIn((carrier["endpoint"], "user-token"), dialled)

    async def test_admit_fails_when_the_join_never_ends(self):
        script = answering([(REQ1, "open")], {"data1p": proposal(USER, REQ1)},
                           lambda qs: [envelope("mod.user.contract_signature", {})]
                           if qs.startswith("user.answer") else None)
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
        script = answering([(REQ1, "open")], {"data1p": proposal(USER, REQ1)},
                           lambda qs: [envelope("error_message", "no power")]
                           if qs.startswith("user.answer") else None)
        c = FakeClient(script)
        with connecting(c), mock.patch.object(joinreq, "POLL", 0):
            with self.assertRaises(jsonops.OpError) as caught:
                await joinreq.admit(NODE, "t", {**NODE, "identity": JOINER}, 5)
            self.assertEqual(str(caught.exception), "no power")
            self.assertEqual(len(asyncio.all_tasks()), 1, "the join is still waiting")
        self.assertTrue(c.closed)


if __name__ == "__main__":
    unittest.main()
