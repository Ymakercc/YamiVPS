"""Local Linux only. Real files made by this test, no network, SSH or services.

Run it as an ordinary user for the account rules, and as root for the
administrator rules. Every request runs the shipped helper as its own process.
"""
import base64
import grp
import hashlib
import json
import os
from pathlib import Path
import pwd
import secrets
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time
import unittest

SOURCE = Path(__file__).resolve().parents[1] / "cmd/yamivps/scripts/host_files.py"
ME = pwd.getpwuid(os.geteuid())
ROOT = os.geteuid() == 0
HOME = os.path.realpath(ME.pw_dir)
STORE = Path("/var/lib/yamivps/backups" if ROOT else HOME + "/.local/share/yamivps/backups")


def digest(data):
    return hashlib.sha256(data).hexdigest()


def request(op, path, **kw):
    q = dict(Wide=True, Op=op, Path=str(path), User=ME.pw_name, UID=str(ME.pw_uid), ID=secrets.token_hex(16), Ref="",
             Parent="", Version="", Hash="", Part="", Before="", Size=0, Offset=0, Commit=False, Deliver=False)
    q.update(kw)
    return q


def call(q, body=b"", code=None):
    data = json.dumps(q).encode() + b"\n" + body
    done = subprocess.run([sys.executable, "-I", "-S", "-B", "-c", code or SOURCE.read_text(encoding="utf-8")],
                          input=data, stdout=subprocess.PIPE, timeout=30)
    if q.get("Stream") and q["Deliver"]:
        return done
    return json.loads(done.stdout)


def commit(q, body=b"", **kw):
    """Probe, then commit exactly what was probed, as the desktop does."""
    first = call(dict(q, Hash="") if q["Op"] in ("upload", "resume", "batch") else q, kw.pop("listing", b""))
    if "Error" in first:
        return first
    q = dict(q, Parent=first["Parent"], Version=first.get("Version", ""), Commit=True, Attempt="a" * 32, **kw)
    if q["Op"] == "rollback":
        q.update(Hash=first["Before"], Size=first["Offset"])
    reply = call(q, body)
    assert reply.pop("Attempt") == "a" * 32
    return reply


def save(path, new, op="replace"):
    return commit(request(op, path, Hash=digest(new), Size=len(new), Version=call(request("preview", path)).get("Version", "")), new)


def upload(path, data, **kw):
    return commit(request("upload", path, Hash=digest(data), Size=len(data)), data, **kw)


def batch(folder, files, **kw):
    rows = [[n, len(d)] for n, d in files]
    full = json.dumps([[n, len(d), digest(d)] for n, d in files]).encode()
    listing = json.dumps(rows).encode()
    q = request("batch", folder, Size=sum(len(d) for _, d in files), Manifest=len(listing))
    first = call(q, listing)
    if "Error" in first:
        return first, first
    q.update(Hash=digest(full), Manifest=len(full), Parent=first["Parent"], Version=first["Version"], Commit=True, Attempt="a" * 32)
    return first, call(q, full + kw.get("body", b"".join(d for _, d in files)))


class Case(unittest.TestCase):
    def setUp(self):
        self.dir = Path(tempfile.mkdtemp(prefix="yv-host-", dir="/srv" if ROOT else HOME))
        self.dir.chmod(0o755)
        self.file = self.dir / "app.conf"
        self.file.write_bytes(b"port = 1\n")
        self.file.chmod(0o640)

        def clean():
            # Only backups of this test's own files, then folders left empty.
            for note in STORE.glob("*/path"):
                if note.read_text().startswith((str(self.dir) + "/", "/etc/yv-test-", "/opt/yv-test-", "/usr/local/yv-test-", "/srv/yv-test-")):
                    shutil.rmtree(note.parent)
            for folder in (STORE, STORE.parent):
                try:
                    folder.rmdir()
                except OSError:
                    break
            shutil.rmtree(self.dir, ignore_errors=True)
        self.addCleanup(clean)

    def refused(self, reply, code):
        self.assertEqual(reply.get("Error"), code, reply)
        self.assertIs(reply.get("NotCommitted"), True)

    def leftovers(self, folder=None):
        return [n for n in os.listdir(folder or self.dir) if n.startswith(".yv-")]

    def versions(self, path):
        return call(request("copies", path))["Copies"]


class Reading(Case):
    def test_any_readable_file(self):
        for name in (".env", ".bashrc", "compose.yml", "token.txt", "app.service", "id_ed25519.pub", "说明 1.txt"):
            path = self.dir / name
            path.write_text("NAME=value\n")
            path.chmod(0o664)
            reply = call(request("preview", path))
            self.assertEqual(base64.b64decode(reply["Body"]), b"NAME=value\n", name)
            self.assertEqual(reply["Locked"], "")
            self.assertEqual(reply["Hash"], digest(b"NAME=value\n"))

    def test_system_file_is_view_only(self):
        for path, code in (("/etc/hostname", "" if ROOT else "owner"), ("/etc/passwd", "system"), ("/etc/fstab", "system"), ("/usr/lib/os-release", "zone" if ROOT else "owner")):
            if os.path.isfile(path):
                reply = call(request("preview", path))
                self.assertEqual(reply["Locked"], code, path)

    def test_keys_never_leave(self):
        for name in ("id_rsa", "id_ed25519", "id_ed25519_work", "id_ecdsa.bak", "ssh_host_rsa_key", "site.key", "a.PFX", "vault.kdbx"):
            (self.dir / name).write_text("plain")
            for op in ("preview", "download", "copies"):
                self.refused(call(request(op, self.dir / name)), "key")
        marker = b"-----BEGIN OPENSSH " + b"PRIVATE KEY-----\n"
        for data in (marker, b"x" * (128 * 1024 - 9) + marker):  # also across a read boundary
            hidden = self.dir / "notes.txt"
            hidden.write_bytes(data)
            for op in ("preview", "download"):
                self.refused(call(request(op, hidden)), "key")
            self.refused(upload(self.dir / "new.txt", data), "key")
            self.assertFalse(self.leftovers())
        for path in ("/etc/shadow", "/etc/shadow-", "/etc/gshadow", "/var/backups/shadow.bak"):
            if os.path.exists(path):
                self.refused(call(request("preview", path)), "key")

    def test_links_and_special_objects(self):
        (self.dir / "link").symlink_to(self.file)
        (self.dir / "folder").symlink_to("/etc")
        os.mkfifo(self.dir / "pipe")
        self.refused(call(request("preview", self.dir / "link")), "link")
        self.refused(call(request("preview", self.dir / "folder/hostname")), "link")
        self.refused(call(request("preview", self.dir / "pipe")), "special")
        self.refused(call(request("preview", self.dir)), "special")
        self.refused(call(request("preview", "/proc/self/environ")), "special")
        self.refused(call(request("preview", self.dir / "none")), "missing")
        self.assertEqual(call(request("resolve", self.dir / "link"))["Real"], str(self.file))
        reply = call(request("resolve", self.dir / "folder"))
        self.assertEqual((reply["Real"], reply["Folder"]), ("/etc", True))
        for bad in ("relative", "/", "//etc/hostname", "/etc/../etc/hostname", "/a\u202eb", "/etc/"):
            self.refused(call(request("preview", bad)), "path")

    def test_text_rules(self):
        for data, ok in ((b"\xef\xbb\xbfbom\r\n", True), ("👩‍💻\n".encode(), True), (b"a\x00b", False), ("a\u202eb".encode(), False),
                         (b"\xff\xfe", False), (b"x" * (1 << 20), True)):
            self.file.write_bytes(data)
            reply = call(request("preview", self.file))
            if ok:
                self.assertEqual(base64.b64decode(reply["Body"]), data)
            else:
                self.refused(reply, "binary")
        self.file.write_bytes(b"x" * ((1 << 20) + 1))
        self.refused(call(request("preview", self.file)), "large")

    def test_download(self):
        first = call(request("download", self.file))
        self.assertNotIn("Body", first)
        q = request("download", self.file, Deliver=True, Version=first["Version"], Parent=first["Parent"])
        self.assertEqual(base64.b64decode(call(q)["Body"]), b"port = 1\n")
        big = os.urandom(1 << 20) * 17
        self.file.write_bytes(big)
        self.refused(call(q), "changed")
        first = call(request("download", self.file))
        done = call(dict(q, Stream=True, Version=first["Version"], Hash=first["Hash"], Size=len(big)))
        self.assertEqual((done.returncode, digest(done.stdout)), (0, digest(big)))
        self.file.write_bytes(big[1:] + b"!")
        self.assertEqual(call(dict(q, Stream=True, Version=first["Version"], Hash=first["Hash"], Size=len(big))).returncode, 1)


class Writing(Case):
    def test_save_keeps_owner_mode_and_attributes(self):
        os.setxattr(self.file, "user.note", b"kept")
        acl = shutil.which("setfacl")
        if acl:
            subprocess.run([acl, "-m", "u:nobody:r", str(self.file)], check=True)
        if ROOT:
            os.chown(self.file, 65534, grp.getgrnam("nogroup").gr_gid if "nogroup" in [g.gr_name for g in grp.getgrall()] else 65534)
        before, attrs = self.file.stat(), {n: os.getxattr(self.file, n) for n in os.listxattr(self.file)}
        self.assertEqual(save(self.file, b"port = 2\n")["Hash"], digest(b"port = 2\n"))
        after = self.file.stat()
        self.assertEqual(self.file.read_bytes(), b"port = 2\n")
        self.assertEqual((before.st_uid, before.st_gid, before.st_mode), (after.st_uid, after.st_gid, after.st_mode))
        self.assertEqual(attrs, {n: os.getxattr(self.file, n) for n in os.listxattr(self.file)})
        self.assertFalse(self.leftovers())
        # The returned version is the one the next save has to name.
        self.assertEqual(save(self.file, b"port = 3\n")["Version"], call(request("preview", self.file))["Version"])

    def test_inherited_acl_is_not_added(self):
        if not shutil.which("setfacl"):
            self.skipTest("acl tools")
        # The home directory may already hand out an ACL, as on GitHub's machines.
        subprocess.run(["setfacl", "-b", str(self.dir), str(self.file)], check=True)
        subprocess.run(["setfacl", "-d", "-m", "u:nobody:rw", str(self.dir)], check=True)
        self.assertEqual(os.listxattr(self.file), [])
        self.assertNotIn("Error", save(self.file, b"port = 2\n"))
        self.assertEqual(os.listxattr(self.file), [])

    def test_stale_or_changed(self):
        old = call(request("preview", self.file))
        self.file.write_bytes(b"port = 9\n")
        q = request("replace", self.file, Version=old["Version"], Parent=old["Parent"], Hash=digest(b"x"), Size=1, Commit=True)
        self.refused(call(q, b"x"), "changed")
        self.assertEqual(self.file.read_bytes(), b"port = 9\n")
        self.refused(call(dict(q, Version=call(request("preview", self.file))["Version"], Hash=digest(b"y")), b"x"), "changed")
        self.assertFalse(self.leftovers())

    def test_line_endings_and_json(self):
        self.refused(save(self.file, b"a\r\nb\n"), "newline")
        data = self.dir / "a.json"
        data.write_bytes(b'{"a":1}')
        self.refused(save(data, b'{"a":'), "json")
        data.write_bytes(b'{"a":1} // note')
        self.assertNotIn("Error", save(data, b'{"a":2} // note'))

    def test_view_only_paths(self):
        for path in ("/etc/ssh/sshd_config", "/etc/ssh/new.conf", "/etc/sudoers.d/x", "/etc/pam.d/x", "/etc/passwd", "/etc/netplan/x.yaml",
                     "/etc/default/grub", "/boot/x", "/etc/systemd/system/ssh.service.d/a.conf", "/etc/systemd/system/sshd.service",
                     HOME + "/.ssh/authorized_keys", str(STORE / "x")):
            for op in ("mkdir", "upload", "replace", "rollback"):
                self.refused(call(request(op, path, Version="0" * 64)), "system")
        first, _ = batch("/etc", [("ssh/x", b"1")])
        self.refused(first, "system" if ROOT else "denied")
        self.refused(call(request("mkdir", "/proc/x")), "special")
        self.refused(call(request("mkdir", self.dir / ".yv-part-x")), "special")

    def test_hard_link_and_setuid(self):
        os.link(self.file, self.dir / "twin")
        self.assertEqual(call(request("preview", self.file))["Locked"], "hardlink")
        self.refused(save(self.file, b"x"), "hardlink")
        os.unlink(self.dir / "twin")
        self.file.chmod(0o4755)
        self.refused(save(self.file, b"x"), "metadata")

    def test_backups_and_restore(self):
        for i in range(2, 25):
            self.assertNotIn("Error", save(self.file, b"port = %d\n" % i))
        found = self.versions(self.file)
        self.assertEqual(len(found), 20)
        self.assertEqual(found, sorted(found, key=lambda c: -c["At"]))
        box = STORE / digest(str(self.file).encode())[:40]
        self.assertEqual((box / "path").read_text(), str(self.file) + "\n")
        self.assertEqual([stat.S_IMODE(p.stat().st_mode) for p in (STORE, box, box / found[0]["Slot"])], [0o700, 0o700, 0o600])
        now = call(request("copies", self.file))["Version"]
        q = request("rollback", self.file, Version=now, Ref=found[5]["Slot"])
        first = call(q)
        self.assertEqual(base64.b64decode(first["Backup"]), b"port = 18\n")
        self.assertNotIn("Error", commit(q))
        self.assertEqual(self.file.read_bytes(), b"port = 18\n")
        self.assertEqual(stat.S_IMODE(self.file.stat().st_mode), 0o640)
        newest = self.versions(self.file)[0]["Slot"]
        self.assertEqual((box / newest).read_bytes(), b"port = 24\n")
        self.refused(call(request("rollback", self.file, Version=call(request("copies", self.file))["Version"], Ref="../../etc/passwd")), "path")

    def test_unsafe_backup_folder(self):
        save(self.file, b"port = 2\n")
        STORE.chmod(0o755)
        self.addCleanup(lambda: STORE.exists() and STORE.chmod(0o700))
        self.refused(save(self.file, b"port = 3\n"), "backup")
        self.assertEqual(self.file.read_bytes(), b"port = 2\n")
        self.assertFalse(self.leftovers())

    def test_new_objects_follow_the_folder(self):
        for mode, file_mode, dir_mode in ((0o755, 0o644, 0o755), (0o700, 0o600, 0o700), (0o777, 0o664, 0o775), (0o750, 0o640, 0o750)):
            folder = self.dir / oct(mode)
            folder.mkdir()
            folder.chmod(mode)
            if ROOT:
                os.chown(folder, 65534, 65534)
            self.assertNotIn("Error", upload(folder / "a.bin", b"\x00\x01"))
            self.assertNotIn("Error", commit(request("mkdir", folder / "sub")))
            self.assertEqual(stat.S_IMODE((folder / "a.bin").stat().st_mode), file_mode)
            self.assertEqual(stat.S_IMODE((folder / "sub").stat().st_mode), dir_mode)
            if ROOT:
                self.assertEqual({(p.stat().st_uid, p.stat().st_gid) for p in folder.iterdir()}, {(65534, 65534)})
        self.refused(commit(request("mkdir", self.dir / "app.conf")), "exists")

    def test_upload_overwrites_with_backup(self):
        self.assertNotIn("Error", upload(self.file, b"\x00new"))
        self.assertEqual((self.file.read_bytes(), stat.S_IMODE(self.file.stat().st_mode)), (b"\x00new", 0o640))
        self.assertEqual(self.versions(self.file)[0]["Size"], 9)
        # A file that appears after the review is never overwritten.
        fresh = self.dir / "fresh"
        q = request("upload", fresh, Hash=digest(b"x"), Size=1)
        first = call(dict(q, Hash=""))
        fresh.write_bytes(b"mine")
        self.refused(call(dict(q, Parent=first["Parent"], Commit=True), b"x"), "changed")
        self.assertEqual(fresh.read_bytes(), b"mine")

    def test_resume(self):
        target, data = self.dir / "big", os.urandom(3 << 20)
        q = request("upload", target, Hash=digest(data), Size=len(data))
        first = call(dict(q, Hash=""))
        cut = call(dict(q, Parent=first["Parent"], Commit=True), data[:1 << 20])
        self.assertEqual((cut["Error"], cut["Partial"], cut["NotCommitted"]), ("partial", True, True))
        self.assertFalse(target.exists())
        q = dict(q, Op="resume", Parent=first["Parent"])
        probe = call(dict(q, Hash=""))
        self.assertEqual((probe["Offset"], probe["Prefix"]), (1 << 20, digest(data[:1 << 20])))
        done = call(dict(q, Offset=probe["Offset"], Part=probe["Part"], Commit=True), data[1 << 20:])
        self.assertNotIn("Error", done)
        self.assertEqual(target.read_bytes(), data)
        self.assertFalse(self.leftovers())


class Interrupted(Case):
    def inject(self, setup):
        """The real helper with one fault placed just before it runs."""
        source = SOURCE.read_text(encoding="utf-8")
        head, tail = source.split('if __name__ == "__main__":')
        return head + setup + '\nif __name__ == "__main__":' + tail

    def attempt(self, setup, new=b"port = 2\n"):
        now = call(request("preview", self.file))
        q = request("replace", self.file, Version=now["Version"], Parent=now["Parent"], Hash=digest(new), Size=len(new), Commit=True)
        try:
            return call(q, new, self.inject(setup))
        except ValueError:
            return None  # the process died without an answer

    def test_failures_before_the_swap(self):
        for number, code in (("ENOSPC", "space"), ("EROFS", "readonly"), ("EPERM", "denied")):
            self.refused(self.attempt("def fail(*a, **k): raise OSError(errno.%s, 'x')\nos.replace = fail" % number), code)
            self.assertEqual(self.file.read_bytes(), b"port = 1\n")
            self.assertFalse(self.leftovers())
        reply = self.attempt("def fail(*a, **k): raise OSError(errno.EIO, 'x')\nos.replace = fail")
        self.assertEqual(reply["Error"], "unknown")
        self.assertNotIn("NotCommitted", reply)

    def test_crash_at_every_step(self):
        # Kill the process at each system call that changes something.
        for call_name in ("fsync", "fchmod", "rename", "replace"):
            for nth in range(1, 7):
                self.file.write_bytes(b"port = 1\n")
                self.attempt("n = [%d]\nreal = os.%s\ndef die(*a, **k):\n    n[0] -= 1\n    if not n[0]: os._exit(9)\n    return real(*a, **k)\nos.%s = die"
                             % (nth, call_name, call_name))
                content = self.file.read_bytes()
                self.assertIn(content, (b"port = 1\n", b"port = 2\n"))
                if content == b"port = 2\n":
                    slot = self.versions(self.file)[0]["Slot"]
                    self.assertEqual((STORE / digest(str(self.file).encode())[:40] / slot).read_bytes(), b"port = 1\n")
                for name in self.leftovers():
                    os.unlink(self.dir / name)

    def test_killed_during_upload(self):
        first = call(request("upload", self.file, Size=1 << 20))
        q = request("upload", self.file, Size=1 << 20, Hash="0" * 64, Parent=first["Parent"], Version=first["Version"], Commit=True)
        child = subprocess.Popen([sys.executable, "-I", "-S", "-B", str(SOURCE)], stdin=subprocess.PIPE, stdout=subprocess.DEVNULL)
        child.stdin.write(json.dumps(q).encode() + b"\n" + b"x" * 300000)
        child.stdin.flush()
        time.sleep(0.5)
        child.send_signal(signal.SIGKILL)
        child.wait()
        child.stdin.close()
        self.assertEqual(self.file.read_bytes(), b"port = 1\n")

    def test_folder_swapped_for_a_link(self):
        other = self.dir / "other"
        other.mkdir()
        reply = self.attempt("import shutil\nreal = back_up\ndef swap(*a):\n    r = real(*a)\n    os.rename(%r, %r)\n    os.symlink(%r, %r)\n    return r\nback_up = swap"
                             % (str(self.dir), str(self.dir) + "-moved", str(other), str(self.dir)))
        moved = Path(str(self.dir) + "-moved")
        self.addCleanup(shutil.rmtree, moved, True)
        self.addCleanup(lambda: self.dir.is_symlink() and self.dir.unlink())
        self.refused(reply, "link")
        self.assertEqual((moved / "app.conf").read_bytes(), b"port = 1\n")


class Many(Case):
    files = [("site/index.html", b"<p>1"), ("site/css/a.css", b"a{}"), ("site/.htaccess", b"x"), ("app.conf", b"port = 7\n"), ("site/empty", b"")]

    def test_folder_upload(self):
        first, reply = batch(self.dir, self.files)
        self.assertEqual((first["Count"], first["Names"]), (1, ["app.conf"]))
        self.assertNotIn("Error", reply)
        for name, data in self.files:
            self.assertEqual((self.dir / name).read_bytes(), data)
        self.assertEqual(stat.S_IMODE(self.file.stat().st_mode), 0o640)
        self.assertEqual(len(self.versions(self.file)), 1)
        self.assertEqual(stat.S_IMODE((self.dir / "site/css").stat().st_mode), 0o755)
        # The same batch again changes nothing and makes no more backups.
        inode = self.file.stat().st_ino
        first, reply = batch(self.dir, self.files)
        self.assertEqual(first["Count"], 5)
        self.assertNotIn("Error", reply)
        self.assertEqual((self.file.stat().st_ino, len(self.versions(self.file))), (inode, 1))

    def test_stops_and_continues(self):
        whole = b"".join(d for _, d in self.files)
        _, reply = batch(self.dir, self.files, body=whole[:6])
        self.assertEqual(reply, dict(Error="partial", Done=1, Failed="site/css/a.css", Attempt="a" * 32))
        self.assertEqual(self.file.read_bytes(), b"port = 1\n")
        self.assertFalse(self.leftovers(self.dir / "site/css"))
        self.assertNotIn("Error", batch(self.dir, self.files)[1])

    def test_nothing_written(self):
        (self.dir / "site").symlink_to("/tmp")
        self.refused(batch(self.dir, self.files)[0], "link")
        for files in ([("../x", b"1")], [("/x", b"1")], [("a//b", b"1")], [("a/./b", b"1")]):
            self.refused(batch(self.dir, files)[0], "path")
        for files in ([("a", b"1"), ("a/b", b"1")], [("a", b"1"), ("a", b"1")], [("%d" % i, b"") for i in range(2001)]):
            self.refused(batch(self.dir, files)[0], "batch")
        self.refused(batch(self.dir, [("one", b"x")], body=b"")[1], "partial")
        self.assertEqual(sorted(os.listdir(self.dir)), ["app.conf", "site"])

    def test_most_files(self):
        files = [("many/%02d/%04d.txt" % (i % 40, i), b"%d" % i) for i in range(2000)]
        start = time.monotonic()
        self.assertNotIn("Error", batch(self.dir, files)[1])
        self.assertEqual(sum(len(f) for _, _, f in os.walk(self.dir / "many")), 2000)
        print("2000 files: %.1f s" % (time.monotonic() - start), file=sys.stderr)


@unittest.skipIf(ROOT, "account rules")
class Account(Case):
    def test_no_permission(self):
        self.refused(call(request("mkdir", "/etc/yv-test")), "denied")
        self.assertIn(call(request("preview", "/etc/sudoers")).get("Error"), ("denied", "missing"))
        (self.dir / "sub").mkdir()
        (self.dir / "sub").chmod(0o555)
        self.refused(upload(self.dir / "sub/a", b"x"), "denied")

    def test_private_folder_stays_private(self):
        code = SOURCE.read_text(encoding="utf-8").replace('if __name__ == "__main__":', "home_dir = lambda: %r\nif 1:" % str(self.dir))
        q = request("mkdir", self.dir / "YamiVPS")
        self.assertNotIn("Error", call(dict(q, Parent=call(q)["Parent"], Commit=True), code=code))
        self.assertEqual(stat.S_IMODE((self.dir / "YamiVPS").stat().st_mode), 0o700)


@unittest.skipUnless(ROOT, "administrator rules")
class Administrator(Case):
    def test_zones(self):
        name = "yv-test-" + secrets.token_hex(4)
        for folder in ("/etc", "/opt", "/usr/local", "/srv"):
            path = Path(folder, name + ".conf")
            self.addCleanup(path.unlink, True)
            self.assertNotIn("Error", upload(path, b"a = 1\n"), folder)
            self.assertNotIn("Error", save(path, b"a = 2\n"))
            parent = os.stat(folder)
            self.assertEqual((path.stat().st_uid, path.stat().st_gid, stat.S_IMODE(path.stat().st_mode)),
                             (parent.st_uid, parent.st_gid, parent.st_mode & 0o664 & ~0o002))
        for path in ("/usr/bin/" + name, "/var/lib/" + name, "/lib/systemd/" + name, "/" + name):
            self.assertIn(call(request("upload", path, Size=1)).get("Error"), ("zone", "link"))

    def test_shadow_by_another_name(self):
        twin = Path("/etc/yv-test-" + secrets.token_hex(4))
        try:
            os.link("/etc/shadow", twin)
        except OSError:
            self.skipTest("cannot link")
        self.addCleanup(twin.unlink)
        self.refused(call(request("preview", twin)), "key")


if __name__ == "__main__":
    unittest.main()
