"""Isolated non-root Linux fixture. Does not read or write the system Nginx directory."""
import contextlib
import errno
import hashlib
import json
import os
from pathlib import Path
import runpy
import secrets
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

CODE = Path(__file__).resolve().parents[1] / "cmd/yamivps/scripts/nginx_sites.py"
ORIGINAL = b"server {\n    listen 80;\n    server_name demo.example;\n    root /var/www/site;\n    client_max_body_size 8m;\n    keepalive_timeout 60;\n}\n"
NAME = "example.conf"


def setup(home):
    assert os.geteuid() != 0 and os.geteuid() == os.getegid()
    file = home / NAME
    file.write_bytes(ORIGINAL)
    file.chmod(0o644)
    return file


FixtureStop = runpy.run_path(str(CODE))["Stop"]


def isolated(home):
    assert os.geteuid() != 0 and home.is_relative_to(Path.home())
    env = runpy.run_path(str(CODE))["run"].__globals__
    def tree():
        fd = os.open(home, env["DIR"])
        return fd, env["digest"](repr(env["stamp"](os.fstat(fd))).encode())
    env.update(OWNER=os.geteuid(), tree=tree, Stop=FixtureStop)
    return env


def invoke(home, req, fail=""):
    env = isolated(home)
    write = env["write_new"]
    swap = env["exchange"]
    read = env["read_file"]
    switched = False
    broken = False
    def saving(fd, name, data, *args):
        if name == fail:
            raise OSError(errno.ENOSPC, "synthetic")
        return write(fd, name, data, *args)
    def changing(folder, name, dest):
        nonlocal switched
        if fail == "exchange":
            raise OSError(errno.EIO, "synthetic")
        swap(folder, name, dest)
        switched = not switched
        if fail == "crash":
            os._exit(73)
        if fail == "third":
            (home / NAME).write_bytes(b"external edit")
    def readback(*args, **kwargs):
        nonlocal broken
        if switched and not broken and fail == "readback" and args[1] == NAME:
            broken = True
            raise OSError(errno.EIO, "synthetic")
        return read(*args, **kwargs)
    sync = os.fsync
    def syncing(fd):
        nonlocal broken
        if switched and not broken and fail == "sync":
            broken = True
            raise OSError(errno.EIO, "synthetic")
        return sync(fd)
    env.update(write_new=saving, exchange=changing, read_file=readback)
    # Process lifetime scoping of all file descriptions and flock locks.
    handles = set()
    real_open = os.open
    def tracking(*a, **kw):
        fd = real_open(*a, **kw)
        handles.add(fd)
        return fd
    try:
        with patch.object(os, "open", new=tracking), patch.object(os, "fsync", new=syncing):
            if fail in ("readonly", "full"):
                from types import SimpleNamespace
                fs = SimpleNamespace(f_flag=os.ST_RDONLY if fail=="readonly" else 0,
                                     f_bavail=0, f_frsize=4096, f_files=1, f_favail=0)
                with patch.object(os,"fstatvfs",return_value=fs):
                    return env["run"](req)
            return env["run"](req)
    except Exception as exc:
        if fail:
            return {"Phase": env["outcome"], "Reason": str(exc)}
        raise
    finally:
        for fd in handles:
            with contextlib.suppress(OSError):
                os.close(fd)


def bridge():
    with tempfile.TemporaryDirectory(dir=Path.home()) as t:
        home = Path(t)
        setup(home)
        for line in sys.stdin.buffer:
            q = json.loads(line)
            reply = invoke(home, q)
            if q["Commit"]:
                reply["Attempt"] = q["Attempt"]
            print(json.dumps(reply), flush=True)


class Config(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(dir=Path.home())
        self.addCleanup(tmp.cleanup)
        self.folder = Path(tmp.name)
        self.file = setup(self.folder)
        env = isolated(self.folder)
        self.refused = env["Stop"]
        self.parse = env["parse"]
        self.render = env["render"]

    def call(self, q, fail=""):
        return invoke(self.folder, q, fail)

    def query(self, op="siteRead", **kw):
        return dict(Op=op, Path=NAME, ID=secrets.token_hex(16), Binding="a"*64,
                    User="root", UID="0", Commit=False, Deliver=False, **kw)

    def plan(self, undo=False):
        v = self.call(self.query())
        q = self.query("siteUndo" if undo else "siteEdit", Version=v["Version"],
                       Ref=v.get("Slot", "") if undo else "", Values=[20, 0, 45])
        p = self.call(q)
        q.update(Commit=True, Attempt=secrets.token_hex(16), Hash=p["Hash"],
                 Parent=p["Parent"], Size=p["Size"])
        return q

    def test_save_restore(self):
        self.assertEqual(self.call(dict(self.query("siteList"),Path=""))["Sites"], [NAME])
        q = self.plan()
        self.assertEqual(list(self.folder.iterdir()), [self.file])
        self.call(q)
        v = self.call(self.query())
        self.assertEqual((v["Values"],v["Slot"]), ([20,0,45], q["ID"]))
        self.assertEqual(self.file.stat().st_mode & 0o777, 0o644)
        original = self.folder / ".yv-nginx" / q["ID"] / "before"
        self.assertEqual(original.read_bytes(), ORIGINAL)
        self.assertEqual(original.stat().st_mode & 0o777, 0o600)
        self.assertNotIn("Slot", self.call(dict(self.query(),Binding="b"*64)))
        undo = self.plan(True)
        self.call(undo)
        self.assertEqual(self.file.read_bytes(), ORIGINAL)
        self.assertEqual(self.call(self.query())["Slot"],undo["ID"])
        with self.assertRaises(self.refused):
            self.call(undo)

    def test_unsafe(self):
        for inp in (b"include extra;",b"load_module example;",b"location / {}",b"# secret",
                    b"listen 80;",b"root /other;",b"keepalive_timeout 20s;",b"client_body_timeout 301s;",
                    b"client_body_timeout 0s;",b"proxy_pass http://invalid;",b"set $value 2;"):
            with self.subTest(inp=inp),self.assertRaises(self.refused):
                self.parse(ORIGINAL.replace(b"}",inp+b"\n}"))
        for values in ([0,0,301],[1,-1,0],[1025,0,0],[True,0,0],["8",0,0]):
            with self.assertRaises(self.refused):
                self.render(ORIGINAL, values)
        for name in ("../bad.conf","/tmp/site.conf","nginx.conf/other",".hidden.conf","secret.conf","x.conf\n"):
            with self.assertRaises(self.refused):
                self.call(dict(self.query(),Path=name))

    def test_bindings(self):
        for key,value in (("Hash","c"*64),("Version","d"*64),("Values",[0,0,0]),("Parent","b"*64)):
            with self.assertRaises(self.refused):
                self.call(dict(self.plan(),**{key:value}))
        q = self.plan()
        self.file.write_bytes(ORIGINAL.replace(b"8m", b"9m"))
        with self.assertRaises(self.refused):
            self.call(q)
        self.assertIn(b"9m", self.file.read_bytes())

    def test_symlink_hardlink_and_mode(self):
        q = self.plan()
        self.file.chmod(0o666)
        with self.assertRaises(self.refused):
            self.call(q)
        self.file.chmod(0o644)
        alt = self.folder / "copy"
        os.link(self.file, alt)
        with self.assertRaises(self.refused):
            self.call(self.query())
        self.file.unlink()
        self.file.symlink_to(alt)
        with self.assertRaises(self.refused):
            self.call(self.query())
        self.assertEqual(alt.read_bytes(), ORIGINAL)

    def test_acl_and_lock(self):
        import fcntl
        with self.file.open() as f:
            fcntl.flock(f, fcntl.LOCK_EX)
            with self.assertRaises(BlockingIOError):
                self.call(self.query())
        os.setxattr(self.file, "user.fixture", b"1")
        with self.assertRaises(self.refused):
            self.call(self.query())

    def test_capacity_before_writes(self):
        for fault, reason in (("readonly","readonly"),("full","space")):
            self.assertEqual(self.call(self.plan(),fault),dict(Phase="before", Reason=reason))
            self.assertEqual(list(self.folder.iterdir()), [self.file])

    def test_host_identity_change(self):
        self.call(self.plan())
        view = self.call(dict(self.query(),Binding="c"*64))
        self.assertNotIn("Slot",view)
        self.assertFalse(view["Interrupted"])
        undo = self.plan(True)
        with self.assertRaises(self.refused):
            self.call(dict(undo,Binding="c"*64))

    def test_before_failure(self):
        for fail in ("before", "stage", "prepared","exchange"):
            q = self.plan()
            result = self.call(q,fail)
            self.assertEqual(result["Phase"],"unknown" if fail=="exchange" else "before")
            self.assertEqual(self.file.read_bytes(),ORIGINAL)

    def test_auto_revert(self):
        for fail in ("sync","readback","verified"):
            q = self.plan()
            inode = self.file.stat().st_ino
            result = self.call(q,fail)
            self.assertEqual(result["Phase"],"reverted",result)
            self.assertEqual(self.file.stat().st_ino,inode)
            self.assertEqual(self.file.read_bytes(), ORIGINAL)

    def test_crash(self):
        q = self.plan()
        pid = os.fork()
        if not pid:
            self.call(q,"crash")
            os._exit(1)
        self.assertEqual(os.waitpid(pid,0)[1],73<<8)
        view = self.call(self.query())
        self.assertTrue(view["Interrupted"])
        foreign = self.call(dict(self.query(),Binding="b"*64))
        self.assertTrue(foreign["Interrupted"])
        self.assertNotIn("Slot",foreign)
        with self.assertRaisesRegex(self.refused,"sitePending"):
            self.call(dict(self.query("siteEdit",Version=view["Version"],Values=[1,1,1]),Binding="b"*64))
        with self.assertRaises(self.refused):
            self.call(dict(self.query("siteUndo",Version=view["Version"],Ref=q["ID"]),Binding="b"*64))
        self.assertEqual(view["Slot"],q["ID"])
        with self.assertRaises(self.refused):
            self.call(self.plan())
        self.call(self.plan(True))
        self.assertEqual(self.file.read_bytes(), ORIGINAL)

    def test_truncated(self):
        q = self.plan()
        self.call(q)
        receipt = self.folder/".yv-nginx"/q["ID"]/"verified"
        for bad in (b"", b"123", b"0"*64):
            receipt.write_bytes(bad)
            self.assertTrue(self.call(self.query())["Interrupted"])
            with self.assertRaisesRegex(self.refused,"sitePending"):
                self.call(self.query("siteEdit",Version=self.call(self.query())["Version"],Values=[1,1,1]))
        self.call(self.plan(True))
        self.assertEqual(self.file.read_bytes(),ORIGINAL)

    def test_foreign_write(self):
        self.assertEqual(self.call(self.plan(),"third")["Phase"],"unknown")
        self.assertEqual(self.file.read_bytes(),b"external edit")

    def test_tamper(self):
        q = self.plan()
        self.call(q)
        undo = self.plan(True)
        (self.folder/".yv-nginx"/q["ID"]/"before").write_bytes(ORIGINAL.replace(b"8m",b"9m"))
        with self.assertRaises(self.refused):
            self.call(undo)
        self.assertNotIn("Slot",self.call(self.query()))

    def test_reserved(self):
        store = self.folder/".yv-nginx"
        store.mkdir(mode=0o700)
        for i in range(126):
            (store/("%032x"%i)).mkdir(mode=0o700)
        self.call(self.plan())
        with self.assertRaises(self.refused):
            self.call(self.plan())
        self.call(self.plan(True))
        self.assertEqual(self.file.read_bytes(),ORIGINAL)

    @unittest.skipUnless(os.getenv("YAMI_NGINX_FIXTURE"),"isolated Nginx binary")
    def test_nginx_parser(self):
        # Only fixed synthetic sites; no production config is loaded or executed.
        exe = os.environ["YAMI_NGINX_FIXTURE"]
        for values in ([0,0,0],[1,1,1],[1024,300,300],[50,0,10]):
            body = self.render(ORIGINAL,values)
            # Keep Nginx -t away from the TCP stack, even on builds that test bind().
            body = body.replace(b"listen 80;", b"listen unix:" + os.fsencode(self.folder / "test.sock") + b";")
            config = b"error_log stderr;\npid local.pid;\nevents {}\nhttp {\naccess_log off;\nclient_body_temp_path body;\nproxy_temp_path proxy;\nfastcgi_temp_path fastcgi;\nuwsgi_temp_path uwsgi;\nscgi_temp_path scgi;\n"+body+b"}\n"
            (self.folder/"test.nginx").write_bytes(config)
            result = subprocess.run([exe,"-t","-e","stderr","-p",str(self.folder)+"/","-c","test.nginx"],
                    cwd=self.folder,timeout=5,capture_output=True)
            self.assertEqual(result.returncode,0,result.stderr)


if __name__ == "__main__":
    if "--bridge" in sys.argv:
        bridge()
    else:
        unittest.main(verbosity=2)
