"""M8.7.5. Ubuntu fixture only. Synthetic files in the current user's test home."""
import os
import stat
import unittest
import hashlib
from unittest.mock import patch

import m82_files as old

worker = old.worker
Refused = worker["Refused"]
LIMIT = worker["LIMIT"]


class ArrangeTests(unittest.TestCase):
    setUp = old.FileCases.setUp
    call = old.FileCases.call
    request = old.FileCases.request

    def pair(self, op="copy", dest="new.txt"):
        return self.request(op, Destination=str(self.folder / dest), Deliver=False)

    def approve(self, req):
        req.update(self.call(req), Commit=True)
        return req

    def test_copy_independent(self):
        self.file.chmod(0o644)
        self.call(self.approve(self.pair()))
        new = self.folder / "new.txt"
        self.assertEqual(new.read_bytes(), b"before")
        self.assertNotEqual(new.stat().st_ino, self.file.stat().st_ino)
        self.assertEqual(stat.S_IMODE(new.stat().st_mode), 0o600)
        self.assertEqual(stat.S_IMODE(self.file.stat().st_mode), 0o644)

    def test_preserve_identity(self):
        st = self.file.stat()
        (self.folder / "子目录").mkdir(mode=0o700)
        for op, name in (("rename", "新.txt"), ("move", "子目录/新.txt")):
            self.call(self.approve(self.pair(op, name)))
            self.assertFalse(self.file.exists())
            self.file = self.folder / name
            now = self.file.stat()
            self.assertEqual((now.st_ino, now.st_mtime_ns, now.st_mode),
                             (st.st_ino, st.st_mtime_ns, st.st_mode))
            self.assertEqual(self.file.read_bytes(), b"before")

    def test_reject_target(self):
        for d in ("../other", "/etc/sample", ".hidden", "id_ed25519", "说明.txt", "secret.txt", "a\nb"):
            with self.subTest(d=d), self.assertRaises(Refused):
                self.call(self.pair(dest=d))
        with self.assertRaises(Refused):
            self.call(self.pair("move", "another"))
        (self.folder / "soft").symlink_to(self.home)
        with self.assertRaises(OSError):
            self.call(self.pair(dest="soft/new.txt"))

    def test_target_race(self):
        for op in ("copy", "rename"):
            dest = self.folder / op
            req = self.approve(self.pair(op, op))
            dest.write_bytes(b"existing")
            with self.assertRaisesRegex(Refused, "exists"):
                self.call(req)
            self.assertEqual(dest.read_bytes(), b"existing")
            self.assertEqual(self.file.read_bytes(), b"before")

    def test_name_changed(self):
        req = self.approve(self.pair("rename"))
        req["Destination"] += "2"
        with self.assertRaisesRegex(Refused, "changed"):
            self.call(req)
        self.assertTrue(self.file.exists())

    def test_replaced_destination_directory(self):
        folder = self.folder / "child"
        folder.mkdir(mode=0o700)
        req = self.approve(self.pair("move", "child/说明.txt"))
        folder.rename(self.folder / "old")
        folder.mkdir(mode=0o700)
        with self.assertRaisesRegex(Refused, "changed"):
            self.call(req)
        self.assertTrue(self.file.exists())

    def test_source_changed(self):
        req = self.approve(self.pair("rename"))
        self.file.write_bytes(b"edited")
        with self.assertRaisesRegex(Refused, "changed"):
            self.call(req)
        self.assertEqual(self.file.read_bytes(), b"edited")

    def test_hardlink(self):
        os.link(self.file, self.folder / "another")
        with self.assertRaises(Refused):
            self.call(self.pair())

    def test_wrong_mode(self):
        self.file.chmod(0o777)
        with self.assertRaises(Refused):
            self.call(self.pair("rename"))

    def test_cross_block(self):
        self.file.write_bytes(b"a" * (worker["CHUNK"]-7) + b"PRIVATE KEY-----")
        with self.assertRaises(Refused):
            self.call(self.pair())

    def test_copy_failure(self):
        req = self.approve(self.pair())
        with patch.object(os, "write", side_effect=OSError(28, "simulated full")):
            with self.assertRaises(OSError):
                self.call(req)
        self.assertEqual(self.file.read_bytes(), b"before")
        self.assertEqual(list(self.folder.iterdir()), [self.file])

    def test_mismatch_stream(self):
        target = self.folder / "bad.bin"
        req = self.request("upload", target, Deliver=False, Stream=True, Size=LIMIT+1,
                           Hash="0"*64, Offset=0)
        self.approve(req)
        with self.assertRaisesRegex(Refused, "changed"):
            self.call(req, b"A"*(LIMIT+1))
        self.assertFalse(target.exists())

    def test_large_copy(self):
        with self.file.open("wb") as f:
            f.truncate(LIMIT+1)
        reply = self.call(self.approve(self.pair()))
        self.assertEqual((self.folder / "new.txt").stat().st_size, LIMIT+1)
        self.assertEqual(reply["Hash"], hashlib.sha256(bytes(LIMIT+1)).hexdigest())

    @unittest.skipUnless(os.environ.get("YAMI_M875_BOUNDARY") == "1", "opt-in sparse 1 GiB")
    def test_max_stream(self):
        # Sparse source and a counting sink avoid allocating a GiB of RAM or output.
        size = 1 << 30
        with self.file.open("wb") as f:
            f.truncate(size)
        req = self.request("download", Deliver=False)
        result = self.call(req)
        self.assertEqual(result["Size"], size)
        req.update(result, Deliver=True, Stream=True)
        received = hashlib.sha256()
        total = 0

        def sink(fd, data):
            nonlocal total
            self.assertEqual(fd, 1)
            self.assertLessEqual(len(data), 128 * 1024)
            received.update(data)
            total += len(data)
            return len(data)

        with patch.object(os, "write", new=sink):
            self.assertIsNone(self.call(req))
        self.assertEqual(total, size)
        self.assertEqual(received.hexdigest(), result["Hash"])

    def test_over_limit(self):
        with self.file.open("wb") as f:
            f.truncate((1 << 30)+1)
        with self.assertRaisesRegex(Refused, "size"):
            self.call(self.pair())
        with self.assertRaisesRegex(Refused, "size"):
            self.call(self.request("download", Deliver=False))


if __name__ == "__main__":
    assert os.geteuid() != 0
    unittest.main(verbosity=2)
