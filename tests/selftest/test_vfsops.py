"""lib/vfsops: the queries a VFS call sends, and how its answer reads."""
import base64
import unittest

from astral.errors import ProtocolError, QueryRejected
from astral.objectid import object_id_of_bytes

from lib import vfsops
from selftest.fakes import FakeClient, envelope

VFS = "02" + "ab" * 32
ENTRY = {"Flags": 0, "ID": "data1file", "Name": "a.txt"}
FOLDER = {"Flags": 1, "ID": "data1dir", "Name": "notes"}
NOT_PERMITTED = [envelope("error_message", "not permitted")]


class TextClient(FakeClient):
    """A FakeClient whose streams take the text form a `vfs.write` body is in."""

    def stream(self, qs, **kw):
        s = super().stream(qs, **kw)

        async def send_bytes(data: bytes):
            s.sent.append(data)
        s.send_bytes = send_bytes
        return s


def answering(reply) -> TextClient:
    return TextClient(lambda qs: reply)


def raising(exc) -> TextClient:
    def reply(qs):
        raise exc
    return TextClient(reply)


class TestQuery(unittest.IsolatedAsyncioTestCase):
    async def test_the_vfs_its_name_and_the_path_go_in_the_query_and_a_missing_one_is_left_out(self):
        c = answering([envelope("eos", None)])
        await vfsops.ls(c, VFS, "/notes/a b")
        await vfsops.ls(c, VFS, "/a", name="swarmstate")
        await vfsops.ls(c, None, None)
        self.assertEqual(c.calls, [
            f"vfs.ls?vfs={VFS}&path=%2Fnotes%2Fa+b&out=json",
            f"vfs.ls?vfs={VFS}&name=swarmstate&path=%2Fa&out=json", "vfs.ls?out=json"])

    async def test_keywords_reach_the_stream(self):
        c = answering([envelope("eos", None)])
        await vfsops.ls(c, VFS, "/", target="node")
        self.assertEqual(c.streams[0].kw, {"raw": True, "target": "node"})


class TestLs(unittest.IsolatedAsyncioTestCase):
    async def test_the_names_of_the_entries_are_answered_in_order(self):
        c = answering([envelope("mod.vfs.entry", FOLDER), envelope("mod.vfs.entry", ENTRY),
                       envelope("eos", None)])
        self.assertEqual(await vfsops.ls(c, VFS, "/"),
                         {"outcome": "allowed", "names": ["notes", "a.txt"]})

    async def test_not_permitted_is_a_refusal(self):
        self.assertEqual(await vfsops.ls(answering(NOT_PERMITTED), VFS, "/"),
                         {"outcome": "refused", "detail": "not permitted"})

    async def test_any_other_error_message_is_an_error_and_no_refusal(self):
        for text in ("no such vfs", "not found", "not a folder"):
            got = await vfsops.ls(answering([envelope("error_message", text)]), VFS, "/")
            self.assertEqual(got, {"outcome": "error", "detail": text})

    async def test_a_rejected_query_is_a_rejection(self):
        got = await vfsops.ls(raising(QueryRejected(1)), VFS, "/")
        self.assertEqual(got["outcome"], "rejected")

    async def test_a_query_rejected_with_another_code_is_an_error(self):
        got = await vfsops.ls(raising(QueryRejected(2)), VFS, "/")
        self.assertEqual(got["outcome"], "error")


class TestStat(unittest.IsolatedAsyncioTestCase):
    async def test_the_id_and_the_folder_flag_are_answered(self):
        self.assertEqual(await vfsops.stat(answering([envelope("mod.vfs.entry", ENTRY)]), VFS, "/a"),
                         {"outcome": "allowed", "id": "data1file", "folder": False})
        self.assertEqual(await vfsops.stat(answering([envelope("mod.vfs.entry", FOLDER)]), VFS, "/n"),
                         {"outcome": "allowed", "id": "data1dir", "folder": True})

    async def test_not_permitted_is_a_refusal(self):
        got = await vfsops.stat(answering(NOT_PERMITTED), VFS, "/a")
        self.assertEqual(got["outcome"], "refused")


class TestRead(unittest.IsolatedAsyncioTestCase):
    async def test_the_bytes_are_answered_as_their_object_id(self):
        got = await vfsops.read(answering(b"hello"), VFS, "/a")
        self.assertEqual(got, {"outcome": "allowed", "size": 5,
                               "id": str(object_id_of_bytes(b"hello"))})

    async def test_a_rejection_is_not_a_refusal_with_a_reason(self):
        got = await vfsops.read(raising(QueryRejected(1)), VFS, "/a")
        self.assertEqual(got["outcome"], "rejected")

    async def test_fetch_raises_the_rejection(self):
        with self.assertRaises(QueryRejected):
            await vfsops.fetch(raising(QueryRejected(1)), VFS, "/a")


class TestWrite(unittest.IsolatedAsyncioTestCase):
    async def test_the_body_is_one_blob_and_its_commit_in_the_text_form(self):
        c = answering([envelope("ack", None), envelope("mod.vfs.entry", ENTRY)])
        got = await vfsops.write(c, VFS, "/a.txt", b"hello")
        self.assertEqual(got, {"outcome": "allowed", "id": "data1file"})
        self.assertEqual(c.calls, [f"vfs.write?vfs={VFS}&path=%2Fa.txt&in=text&out=json"])
        self.assertEqual(c.sent(), [
            b"#[]:" + base64.b64encode(b"hello") + b"\n#[mod.objects.commit_msg]\n"])

    async def test_a_refusal_is_a_refusal(self):
        got = await vfsops.write(answering(NOT_PERMITTED), VFS, "/a.txt", b"x")
        self.assertEqual(got, {"outcome": "refused", "detail": "not permitted"})

    async def test_an_ack_without_an_entry_is_an_error(self):
        got = await vfsops.write(answering([envelope("ack", None)]), VFS, "/a.txt", b"x")
        self.assertEqual(got["outcome"], "error")

    async def test_a_lost_refusal_reads_reset(self):
        for exc in (ConnectionResetError("Connection lost"), ProtocolError("stream ended")):
            got = await vfsops.write(raising(exc), VFS, "/a.txt", b"x")
            self.assertEqual(got["outcome"], "reset", exc)


class TestRemove(unittest.IsolatedAsyncioTestCase):
    async def test_an_ack_is_allowed_and_not_permitted_is_refused(self):
        self.assertEqual(await vfsops.remove(answering([envelope("ack", None)]), VFS, "/a"),
                         {"outcome": "allowed"})
        got = await vfsops.remove(answering(NOT_PERMITTED), VFS, "/a")
        self.assertEqual(got["outcome"], "refused")


if __name__ == "__main__":
    unittest.main()
