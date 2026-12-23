"""Local Linux only. Synthetic home, no network, SSH, sudo or account changes."""
import base64
import ctypes
import errno
import hashlib
import io
import json
import os
from pathlib import Path
import pwd
import runpy
import secrets
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

SOURCE = Path(__file__).resolve().parents[1] / "cmd/yamivps/scripts/managed_files.py"
worker = runpy.run_path(str(SOURCE))
real = pwd.getpwuid(os.geteuid())


def digest(data):
    return hashlib.sha256(data).hexdigest()


class FileCases(unittest.TestCase):
    def setUp(self):
        # A real, private path below the test user's home. Only replace the
        # reported home; all kernel operations use real Linux descriptors.
        self.tmp = tempfile.TemporaryDirectory(prefix="yv-m82-", dir=real.pw_dir)
        self.addCleanup(self.tmp.cleanup)
        self.home = Path(self.tmp.name)
        fake = pwd.struct_passwd((*real[:5], self.tmp.name, real.pw_shell))
        p = patch.object(pwd, "getpwuid", return_value=fake)
        p.start()
        self.addCleanup(p.stop)
        self.folder = self.home / "YamiVPS"
        self.folder.mkdir(mode=0o700)
        self.file = self.folder / "说明.txt"
        self.file.write_bytes(b"before")
        self.file.chmod(0o600)

    def request(self, op, target=None, **kw):
        return dict(Op=op, User=real.pw_name, UID=str(os.geteuid()), Path=str(target or self.file),
                    Commit=False, ID=secrets.token_hex(16), Parent="", Version="", **kw)

    def call(self, q, data=b""):
        # The deployed script is a one-request process. Release every fd at
        # request end, including locks held on failed operations.
        orig = os.open
        opened = set()
        def track(*a, **kw):
            fd = orig(*a, **kw)
            opened.add(fd)
            return fd
        try:
            with patch.object(os, "open", side_effect=track):
                return worker["run"](q, io.BytesIO(data))
        finally:
            for fd in opened:
                try:
                    os.close(fd)
                except OSError:
                    pass

    def plan(self, op="replace", data=b"after", target=None, **kw):
        q = self.request(op, target, **kw)
        if op in ("replace", "rollback"):
            q["Version"] = self.call(self.request("preview", target))["Version"]
        v = self.call(q)
        q.update(Commit=True, Size=len(data), Hash=digest(data), Parent=v["Parent"],
                 Part=v.get("Part", ""), Offset=v.get("Offset", 0))
        return q

    def test_text_and_rollback(self):
        q = self.plan()
        out = self.call(q, b"after")
        self.assertEqual(out["Hash"], digest(b"after"))
        self.assertEqual(self.file.stat().st_mode & 0o777, 0o600)
        back = self.plan("rollback", b"before", Ref=q["ID"], Before=digest(b"before"))
        self.call(back, b"before")
        self.assertEqual(self.file.read_bytes(), b"before")

    def test_conflict(self):
        q = self.plan()
        self.file.write_bytes(b"remote")
        with self.assertRaises(worker["Refused"]):
            self.call(q, b"after")
        self.assertEqual(self.file.read_bytes(), b"remote")

    def test_parent_and_owner(self):
        q = self.plan()
        self.folder.chmod(0o755)
        with self.assertRaises(worker["Refused"]):
            self.call(q, b"after")
        self.folder.chmod(0o700)
        self.folder.rename(self.home/"old")
        self.folder.mkdir(mode=0o700)
        with self.assertRaises(worker["Refused"]):
            self.call(q, b"after")
        self.assertEqual((self.home/"old"/self.file.name).read_bytes(), b"before")

    def test_objects(self):
        (self.folder/"sym").symlink_to(self.file)
        os.mkfifo(self.folder/"fifo")
        os.link(self.file, self.folder/"hard")
        for name in ("fifo", "sym", "hard", "../bad", ".env", "id_rsa", "password", "a\u202etxt"):
            with self.subTest(name=name), self.assertRaises(worker["Refused"]):
                self.call(self.request("preview", self.folder/name))

    def test_size_encoding_and_empty(self):
        for data in (b"", b"a"*65536):
            self.file.write_bytes(data)
            self.assertEqual(base64.b64decode(self.call(self.request("preview"))["Body"]), data)
        for data in (b"a"*65537, b"\0", b"\xff"):
            self.file.write_bytes(data)
            with self.assertRaises(worker["Refused"]):
                self.call(self.request("preview"))

    def test_backup_and_no_space(self):
        q = self.plan()
        (self.folder/(".yv-backup-"+q["ID"])).touch()
        with self.assertRaises(FileExistsError):
            self.call(q, b"after")
        with patch.object(os, "write", side_effect=OSError("full")), self.assertRaises(OSError):
            self.call(self.plan(), b"after")
        self.assertEqual(self.file.read_bytes(), b"before")

    def test_publish_receipts(self):
        # Exercise the real one-request JSON entry point as well as run().
        # No privileged storage changes are needed to simulate write errors.
        for phase in ("temp", "full", "backup", "sync", "publish", "after", "post_sync"):
            with self.subTest(phase=phase):
                self.file = self.folder / (phase + ".txt")
                self.file.write_bytes(b"before")
                self.file.chmod(0o600)
                q = self.plan()
                q["Attempt"] = secrets.token_hex(16)
                opened = set()
                real_open, real_replace, real_sync = os.open, os.replace, os.fsync
                published = False

                def track(name, *args, **kw):
                    if phase == "temp" and name == ".yv-part-" + q["ID"]:
                        raise OSError("temporary storage unavailable")
                    if phase == "backup" and name == ".yv-backup-" + q["ID"]:
                        raise OSError("backup unavailable")
                    fd = real_open(name, *args, **kw)
                    opened.add(fd)
                    return fd

                def replace(*args, **kw):
                    nonlocal published
                    if phase == "publish":
                        raise OSError("publish failed")
                    real_replace(*args, **kw)
                    published = True
                    if phase == "after":
                        raise OSError("lost result")

                def sync(fd):
                    if phase == "sync" or (phase == "post_sync" and published):
                        raise OSError("sync failed")
                    real_sync(fd)

                def fail(*args):
                    raise OSError("full")

                data = io.BytesIO(json.dumps(q).encode() + b"\nafter")
                output = io.StringIO()
                try:
                    with patch.object(os, "open", track), patch.object(os, "replace", replace), \
                            patch.object(os, "write", fail if phase == "full" else os.write), \
                            patch.object(os, "fsync", sync), \
                            patch.object(sys, "stdin", io.TextIOWrapper(data)), patch.object(sys, "stdout", output):
                        runpy.run_path(str(SOURCE), run_name="__main__")
                finally:
                    for fd in opened:
                        try:
                            os.close(fd)
                        except OSError:
                            pass
                response = json.loads(output.getvalue())
                self.assertEqual(response["Attempt"], q["Attempt"])
                intact = self.file.read_bytes() == b"before"
                self.assertEqual(intact, phase not in ("after", "post_sync"))
                self.assertEqual(self.file.read_bytes(), b"before" if intact else b"after")
                if phase in ("publish", "after", "post_sync"):
                    self.assertNotIn("NotCommitted", response)
                    self.assertEqual(response["Error"], "unknown")
                    self.assertEqual((self.folder / (".yv-backup-" + q["ID"])).read_bytes(), b"before")
                else:
                    self.assertIs(response["NotCommitted"], True)
                    self.assertIn(response["Error"], ("unsafe", "storage"))
                print("E06", phase, "original_intact=", intact, "not_committed=", response.get("NotCommitted"))

    def test_interrupted(self):
        dest = self.folder/"new.txt"
        q = self.plan("upload", b"123456", dest)
        with self.assertRaises(worker["Refused"]):
            self.call(q, b"123")
        self.assertFalse(dest.exists())
        r = self.request("resume", dest)
        r.update(ID=q["ID"], Parent=q["Parent"])
        v = self.call(r)
        self.assertEqual(v["Offset"], 3)
        r.update(Commit=True, Size=6, Hash=digest(b"123456"), Offset=3, Part=v["Part"])
        self.call(r, b"456")
        self.assertEqual(dest.read_bytes(), b"123456")
        with self.assertRaises(worker["Refused"]):
            self.call(q, b"123456")

    def test_mkdir_and_json(self):
        sub = self.folder/"data"
        self.call(self.plan("mkdir", b"", sub))
        self.assertEqual(sub.stat().st_mode & 0o777, 0o700)
        dest = sub/"a.json"
        dest.write_bytes(b"{}")
        with self.assertRaises(worker["Refused"]):
            self.call(self.plan("replace", b"[", dest), b"[")
        self.assertEqual(dest.read_bytes(), b"{}")

    def test_denied(self):
        for dest in (self.home/"no.txt", Path("/etc/blocked.txt"), Path("/root/YamiVPS/test")):
            with self.assertRaises(worker["Refused"]):
                self.call(self.request("upload", dest))
        q = self.request("preview")
        q["UID"] = "-1"
        with self.assertRaises(worker["Refused"]):
            self.call(q)

    def test_download_requires_confirmation(self):
        q = self.request("download")
        meta = self.call(q)
        self.assertNotIn("Body", meta)
        q.update(Deliver=True, Parent=meta["Parent"], Version=meta["Version"])
        self.assertEqual(base64.b64decode(self.call(q)["Body"]), b"before")
        self.file.write_bytes(b"changed")
        with self.assertRaises(worker["Refused"]):
            self.call(q)
        self.file.write_bytes(b"-----BEGIN OPENSSH PRIVATE KEY-----")
        with self.assertRaises(worker["Refused"]):
            self.call(self.request("download"))

    def test_root_policy_without_elevation(self):
        fake = pwd.struct_passwd(("root", "x", 0, 0, "", "/root", "/bin/sh"))
        with patch.object(os, "geteuid", return_value=0), patch.object(pwd, "getpwuid", return_value=fake), patch.object(os, "open") as opened:
            for name in ("/etc/example", "/tmp/data", "/root/.ssh/config", "/root/test.txt"):
                q = self.request("upload", Path(name))
                q.update(User="root", UID="0")
                with self.assertRaises(worker["Refused"]):
                    self.call(q)
            opened.assert_not_called()

    def test_attributes_and_line_breaks(self):
        q = self.plan()
        os.setxattr(self.file, "user.m82", b"fixture")
        with self.assertRaises(worker["Refused"]):
            self.call(q, b"after")
        self.assertEqual(self.file.read_bytes(), b"before")
        os.removexattr(self.file, "user.m82")
        self.file.write_bytes(b"a\r\nb\nc")
        with self.assertRaises(worker["Refused"]):
            self.plan()

    def test_untrusted_resume(self):
        dest = self.folder/"new.txt"
        q = self.plan("upload", b"123456", dest)
        with self.assertRaises(worker["Refused"]):
            self.call(q, b"123")
        r = self.request("resume", dest)
        r.update(ID=q["ID"], Parent=q["Parent"])
        v = self.call(r)
        r.update(Commit=True, Size=6, Hash=digest(b"123456"), Offset=3, Part=v["Part"])
        tmp = self.folder/(".yv-part-"+q["ID"])
        tmp.write_bytes(b"abc")
        with self.assertRaises(worker["Refused"]):
            self.call(r, b"456")
        self.assertEqual(tmp.read_bytes(), b"abc")
        self.assertFalse(dest.exists())

    def test_directory_only(self):
        hidden = self.home / ".ssh"
        hidden.mkdir()
        (hidden / "authorized_keys").write_text("synthetic-only", encoding="utf8")
        (hidden / "link").symlink_to(self.folder, target_is_directory=True)
        os.mkfifo(hidden / "pipe")
        q = self.request("list", hidden, Deliver=False)
        if os.geteuid() != 0:
            with self.assertRaises(worker["Refused"]):
                self.call(q)
        # Simulate root's identity only. Directory descriptors and symlink checks use the kernel.
        principal = pwd.struct_passwd(("root", "x", 0, 0, "", str(self.folder), "/bin/false"))
        q.update(User="root", UID="0")
        with patch.object(os, "geteuid", return_value=0), patch.object(pwd, "getpwuid", return_value=principal):
            listing = self.call(q)["Listing"]
            self.assertNotIn("synthetic-only", json.dumps(listing))
            rows = {r["Name"]: r for r in listing["Rows"]}
            self.assertIn("authorized_keys", rows)
            self.assertTrue(rows["link"]["Link"])
            self.assertFalse(rows["pipe"]["Directory"])
            for override in (dict(Deliver=True), dict(Commit=True), dict(Path=str(hidden) + "/.."),
                             dict(Path=str(hidden / "link")), dict(Op="preview", Path=str(hidden / "authorized_keys"))):
                with self.assertRaises((worker["Refused"], OSError)):
                    self.call(dict(q, **override))

    def recovery(self, op="quarantine", slot="", path=None):
        return self.request(op, path, Binding="a"*64, Ref=slot, Deliver=False)

    def prepared(self, op="quarantine", slot=""):
        q = self.recovery(op, slot)
        out = self.call(q)
        q.update(Commit=True, Ref=out.pop("Slot"), **out)
        return q

    def test_recovery_roundtrip(self):
        original = self.file.stat()
        listing = self.recovery("bin", path=self.folder)
        self.assertEqual(self.call(listing)["Trash"], [])
        for data in (b"", b"binary\0data", b"repeat"):
            self.file.write_bytes(data)
            q = self.prepared()
            self.assertFalse((self.folder/".yv-quarantine").exists() and self.call(listing)["Trash"])
            self.call(q)
            self.assertFalse(self.file.exists())
            item, = self.call(listing)["Trash"]
            self.assertEqual(item["Name"], self.file.name)
            with self.assertRaises((OSError, worker["Refused"])):
                self.call(q)
            back = self.prepared("restore", item["Slot"])
            self.call(back)
            self.assertEqual(self.call(listing)["Trash"], [])
            self.assertEqual(self.file.read_bytes(), data)
            self.assertEqual(self.file.stat().st_ino, original.st_ino)
            self.assertEqual(self.file.stat().st_mode, original.st_mode)
            with self.assertRaises((OSError, worker["Refused"])):
                self.call(back)

    def test_recovery_rejects_conflicts(self):
        q = self.prepared()
        self.file.write_bytes(b"modified")
        with self.assertRaises(worker["Refused"]):
            self.call(q)
        self.assertEqual(self.file.read_bytes(), b"modified")
        q = self.prepared()
        self.call(q)
        slot = q["Ref"]
        back = self.prepared("restore", slot)
        held = self.folder/".yv-quarantine"/slot/self.file.name
        self.file.write_bytes(b"new")
        with self.assertRaises(worker["Refused"]):
            self.call(back)
        self.assertEqual(self.file.read_bytes(), b"new")
        self.assertEqual(held.read_bytes(), b"modified")
        self.file.unlink()
        for field, value in (("Binding","b"*64), ("Ref","../bad"), ("Version","f"*64), ("Path",str(self.folder/"alias"))):
            with self.subTest(field=field), self.assertRaises((OSError,worker["Refused"])):
                self.call(dict(back, **{field:value}))
        held.write_bytes(b"tampered")
        with self.assertRaises(worker["Refused"]):
            self.call(self.recovery("restore",slot))
        self.assertFalse(self.file.exists())

    def test_recovery_racing_destination(self):
        q = self.prepared()
        self.call(q)
        back = self.prepared("restore",q["Ref"])
        real_move = worker["move_once"]
        def race(src,dst,name):
            self.file.write_bytes(b"competing")
            real_move(src,dst,name)
        with patch.dict(worker["run"].__globals__, move_once=race), self.assertRaises(worker["Refused"]):
            self.call(back)
        self.assertEqual(self.file.read_bytes(), b"competing")
        held = self.folder/".yv-quarantine"/q["Ref"]/self.file.name
        self.assertEqual(held.read_bytes(), b"before")

    def test_recovery_rejects_unsafe(self):
        link = self.folder/"link"
        link.symlink_to(self.file)
        os.mkfifo(self.folder/"fifo")
        for item in (link, self.folder/"fifo", self.folder, self.home/"other", self.folder/".env"):
            with self.subTest(item=item), self.assertRaises((OSError,worker["Refused"])):
                self.call(self.recovery(path=item))
        os.link(self.file, self.folder/"hard")
        with self.assertRaises(worker["Refused"]):
            self.prepared()
        (self.folder/"hard").unlink()
        self.file.write_bytes(b"-----BEGIN PRIVATE KEY-----")
        with self.assertRaises(worker["Refused"]):
            self.prepared()
        self.file.write_bytes(b"before")
        q = self.prepared()
        store = self.folder/".yv-quarantine"
        store.symlink_to(self.home)
        with self.assertRaises((OSError,worker["Refused"])):
            self.call(q)
        store.unlink()
        store.mkdir(mode=0o755)
        store.chmod(0o755)
        with self.assertRaises(worker["Refused"]):
            self.call(q)
        self.assertEqual(self.file.read_bytes(), b"before")

    def test_recovery_bad_neighbor(self):
        q = self.prepared()
        self.call(q)
        store = self.folder/".yv-quarantine"
        (store / ("0"*32 + "-" + "0"*64)).symlink_to(self.folder, target_is_directory=True)
        (store/"invalid").write_text("ignore")
        listing = self.call(self.recovery("bin", path=self.folder))
        self.assertEqual(listing["Skipped"], 2)
        self.assertEqual(len(listing["Trash"]), 1)
        self.call(self.prepared("restore", listing["Trash"][0]["Slot"]))
        self.assertEqual(self.file.read_bytes(), b"before")
        self.assertEqual((store/"invalid").read_text(), "ignore")

    def test_recovery_preflight(self):
        q = self.prepared()
        for flag, blocks, files, code in ((os.ST_RDONLY, 20, 10, "readonly"),
                                           (0, 0, 10, "space"), (0, 20, 1, "space")):
            space = SimpleNamespace(f_flag=flag, f_bavail=blocks, f_files=50, f_favail=files)
            with patch.object(os, "fstatvfs", return_value=space):
                with self.assertRaisesRegex(worker["Refused"], code):
                    self.call(q)
            self.assertFalse((self.folder/".yv-quarantine").exists())
            self.assertEqual(self.file.read_bytes(), b"before")

    def test_recovery_rename_rejected(self):
        scope = worker["run"].__globals__
        for number, code in ((errno.ENOSPC, "space"), (errno.EDQUOT, "quota"), (errno.EROFS, "readonly")):
            q = self.prepared()
            with patch.dict(scope, rename_function=lambda: (lambda *args: -1)), \
                    patch.object(ctypes, "get_errno", return_value=number):
                with self.assertRaisesRegex(worker["Refused"], code):
                    self.call(q)
                self.assertFalse(scope["sent"])
                self.assertTrue(scope["touched"])
            self.assertEqual(self.file.read_bytes(), b"before")
            self.assertTrue((self.folder/".yv-quarantine"/q["Ref"]).is_dir())

    def test_recovery_rename_io_uncertain(self):
        scope = worker["run"].__globals__
        q = self.prepared()
        # The kernel can report a storage error at the commit boundary.
        # A synthetic EIO must never result in NotCommitted.
        for direction in ("quarantine", "restore"):
            if direction == "restore":
                q = self.prepared()
                self.call(q)
                q = self.prepared("restore", q["Ref"])
            with patch.dict(scope, rename_function=lambda: (lambda *args: -1), sent=False, touched=False), \
                    patch.object(ctypes, "get_errno", return_value=errno.EIO):
                with self.assertRaisesRegex(worker["Refused"], "sync"):
                    self.call(q)
                self.assertTrue(scope["sent"])
            held = self.folder/".yv-quarantine"/q["Ref"]/self.file.name
            self.assertEqual(held.exists(), direction == "restore")
            self.assertEqual((held if held.exists() else self.file).read_bytes(), b"before")
        self.call(q)
        self.assertEqual(self.file.read_bytes(), b"before")

    def test_recovery_listing_limits(self):
        q = self.prepared()
        self.call(q)
        store = self.folder/".yv-quarantine"
        listing = self.recovery("bin", path=self.folder)
        for i in range(128):
            (store/str(i)).mkdir()
        result = self.call(listing)
        self.assertEqual(result["Skipped"], 128)
        self.assertEqual(result["Trash"][0]["Slot"], q["Ref"])
        self.assertFalse(result["Truncated"])
        for i in range(128, 513):
            (store/str(i)).mkdir()
        result = self.call(listing)
        self.assertTrue(result["Truncated"])
        self.assertEqual(len(result["Trash"]) + result["Skipped"], 512)
        self.call(self.prepared("restore", q["Ref"]))
        self.assertEqual(self.file.read_bytes(), b"before")
        with self.assertRaisesRegex(worker["Refused"], "bin"):
            self.prepared()

    def test_recovery_io_failures(self):
        q = self.prepared()
        with patch.object(os,"fsync",side_effect=OSError("disk full")), self.assertRaises(OSError):
            self.call(q)
        self.assertEqual(self.file.read_bytes(), b"before")
        real_move = worker["move_once"]
        def interrupt(src,dst,name):
            real_move(src,dst,name)
            raise OSError("lost receipt")
        with patch.dict(worker["run"].__globals__, move_once=interrupt), self.assertRaises(OSError):
            self.call(q)
        self.assertFalse(self.file.exists())
        listing = self.recovery("bin",path=self.folder)
        item, = self.call(listing)["Trash"]
        self.call(self.prepared("restore",item["Slot"]))
        self.assertEqual(self.file.read_bytes(),b"before")

    def test_bad_backup(self):
        q = self.plan()
        self.call(q, b"after")
        r = self.plan("rollback", b"before", Ref=q["ID"], Before=digest(b"before"))
        (self.folder/(".yv-backup-"+q["ID"])).write_bytes(b"modified")
        with self.assertRaises(worker["Refused"]):
            self.call(r, b"before")
        self.assertEqual(self.file.read_bytes(), b"after")


if __name__ == "__main__":
    unittest.main(verbosity=2)
