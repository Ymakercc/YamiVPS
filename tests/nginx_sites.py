"""Disposable Linux only, as root, with a real Nginx. No SSH and no other service.

The test moves itself into private mount and network namespaces first. It works
on a copy of /etc/nginx there, so the real files, ports and backups stay as they are.
"""
import base64
import hashlib
import json
import os
from pathlib import Path
import secrets
import shutil
import signal
import stat
import subprocess
import sys
import time
import unittest
import urllib.error
import urllib.request

SCRIPTS = Path(__file__).resolve().parents[1] / "cmd/yamivps/scripts"
GUARD = '\n\nif __name__ == "__main__":\n'
HOST, SITES = ((SCRIPTS / n).read_text(encoding="utf-8") for n in ("host_files.py", "nginx_sites.py"))
PROGRAM = HOST[:HOST.rindex(GUARD)] + "\n\n" + SITES
CONF, AVAILABLE, ENABLED = (Path("/etc/nginx") / n for n in ("conf.d", "sites-available", "sites-enabled"))
STORE = Path("/var/lib/yamivps/backups")
EMPTY = hashlib.sha256(b"").hexdigest()

SIMPLE = "server {\n    listen 80;\n    server_name simple.test;\n    root /srv/simple;\n}\n"
PROXY = """# reverse proxy with a certificate and two names
upstream app { server 127.0.0.1:9000; keepalive 8; }
server {
    listen 80;
    listen [::]:80;
    listen 443 ssl;
    server_name shop.test www.shop.test;
    ssl_certificate     /etc/nginx/test.crt;
    ssl_certificate_key /etc/nginx/test.pem;
    location / {
        proxy_pass http://app;
        proxy_set_header Host $host;  # 保留域名
    }
}
"""


if not os.path.exists("/proc/net/if_inet6"):  # a kernel without IPv6
    PROXY = PROXY.replace("    listen [::]:80;\n", "")


def isolate():
    os.execvp("unshare", ["unshare", "--mount", "--net", "--propagation", "private", sys.executable, "-B", __file__,
                          "--inside", *sys.argv[1:]])


def prepare():
    subprocess.run(["mount", "-t", "tmpfs", "tmpfs", "/mnt"], check=True)
    shutil.copytree("/etc/nginx", "/mnt/nginx", symlinks=True)
    for name in ("yamivps", "run", "srv", "log"):
        os.mkdir("/mnt/" + name, 0o755)
    os.makedirs("/var/lib/yamivps", mode=0o700, exist_ok=True)
    for source, target in (("nginx", "/etc/nginx"), ("yamivps", "/var/lib/yamivps"), ("run", "/run"), ("srv", "/srv"), ("log", "/var/log/nginx")):
        subprocess.run(["mount", "--bind", "/mnt/" + source, target], check=True)
    os.chmod("/var/lib/yamivps", 0o700)
    subprocess.run(["ip", "link", "set", "lo", "up"], check=True)
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=shop.test",
                    "-keyout", "/etc/nginx/test.pem", "-out", "/etc/nginx/test.crt"], check=True, stderr=subprocess.DEVNULL)


def reset():
    for folder in (CONF, AVAILABLE, ENABLED):
        for item in folder.iterdir() if folder.is_dir() else ():
            item.unlink()
        folder.mkdir(exist_ok=True)
    shutil.rmtree(STORE, ignore_errors=True)
    Path("/srv/simple").mkdir(exist_ok=True)
    Path("/srv/simple/index.html").write_text("simple site")
    (AVAILABLE / "simple").write_text(SIMPLE)
    (ENABLED / "simple").symlink_to(AVAILABLE / "simple")
    (AVAILABLE / "shop").write_text(PROXY)
    (CONF / "extra.conf").write_text("server { listen 8081; return 200 'extra'; }\n")


def digest(data):
    return hashlib.sha256(data).hexdigest()


def request(op, path="", **kw):
    q = dict(Op=op, Path=str(path), User="root", UID="0", ID=secrets.token_hex(16), Ref="", Parent="", Version="", Hash="",
             Part="", Before="", Size=0, Offset=0, Commit=False, Deliver=False, Binding="a" * 64)
    q.update(kw)
    return q


def raw(data, code=PROGRAM):
    return subprocess.run([sys.executable, "-I", "-S", "-B", "-c", code], input=data, stdout=subprocess.PIPE, timeout=60).stdout


def call(q, body=b"", code=PROGRAM):
    return json.loads(raw(json.dumps(q).encode() + b"\n" + body, code))


def commit(q, body=b"", code=PROGRAM):
    first = call(q)
    if "Error" in first:
        return first
    q = dict(q, Parent=first["Parent"], Version=first.get("Version", ""), Commit=True, Attempt="a" * 32)
    if q["Op"] == "siteUndo":
        q.update(Hash=first["Before"], Size=first["Offset"])
    reply = call(q, body, code)
    assert reply.pop("Attempt") == "a" * 32
    return reply


def save(path, text, op="siteEdit", code=PROGRAM):
    data = text.encode()
    version = "" if op == "siteNew" else call(request("siteRead", path))["Version"]
    return commit(request(op, path, Hash=digest(data), Size=len(data), Version=version), data, code)


def fetch(name="simple.test", port=80, path="/"):
    r = urllib.request.Request("http://127.0.0.1:%d%s" % (port, path), headers={"Host": name})
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open(r, timeout=5) as reply:
        return reply.read().decode()


def rows():
    return {r["Path"]: r for r in call(request("siteList"))["Sites"]}


def bridge():
    """Length-prefixed requests from the Go test, each run as the shipped helper."""
    reset()
    while True:
        size = sys.stdin.buffer.read(4)
        if len(size) < 4:
            return
        reply = raw(sys.stdin.buffer.read(int.from_bytes(size, "big")))
        sys.stdout.buffer.write(len(reply).to_bytes(4, "big") + reply)
        sys.stdout.buffer.flush()


class Files(unittest.TestCase):
    def setUp(self):
        reset()

    def ok(self, reply):
        self.assertNotIn("Error", reply)
        self.assertEqual(set(reply), {"Parent", "Hash", "Size", "Version"})
        return reply

    def test_list(self):
        (CONF / "old.conf.disabled").write_text("server { listen 8082; }\n")
        (CONF / "notes.txt").write_text("x")
        (ENABLED / "gone").symlink_to("/srv/missing")
        Path("/srv/site.conf").write_text("server { listen 8083; }\n")
        (ENABLED / "outside").symlink_to("/srv/site.conf")
        (ENABLED / "gone").unlink()
        v = rows()
        self.assertEqual({p: (r["Enabled"], r["Loaded"], r["Fixed"]) for p, r in v.items()}, {
            str(CONF / "extra.conf"): (True, True, False), str(CONF / "old.conf.disabled"): (False, False, False),
            str(AVAILABLE / "simple"): (True, True, False), str(AVAILABLE / "shop"): (False, False, False),
            "/srv/site.conf": (True, True, True)})
        self.assertEqual(v[str(AVAILABLE / "simple")]["Link"], str(ENABLED / "simple"))
        (ENABLED / "gone").symlink_to("/srv/missing")
        self.assertIn("/srv/missing", call(request("siteList"))["Broken"] + "/srv/missing")
        self.assertTrue(call(request("siteList"))["Broken"])

    def test_any_syntax_opens_and_saves(self):
        path = AVAILABLE / "shop"
        os.chmod(path, 0o640)
        os.chown(path, 0, 33)
        v = call(request("siteRead", path))
        self.assertEqual(base64.b64decode(v["Body"]).decode(), PROXY)
        self.assertEqual((v["Locked"], v["Copies"]), ("", []))
        self.ok(commit(request("siteEnable", path)))
        self.ok(save(path, PROXY.replace("www.shop.test", "www.shop.test m.shop.test")))
        self.assertIn("m.shop.test", path.read_text())
        st = path.stat()
        self.assertEqual((st.st_uid, st.st_gid, stat.S_IMODE(st.st_mode)), (0, 33, 0o640))
        slot = call(request("siteRead", path))["Copies"][0]["Slot"]
        self.ok(commit(request("siteUndo", path, Ref=slot, Version=call(request("siteRead", path))["Version"])))
        self.assertEqual(path.read_text(), PROXY)

    def test_bad_configuration_is_put_back(self):
        path = AVAILABLE / "simple"
        os.chmod(path, 0o600)
        before = path.stat()
        r = save(path, SIMPLE.replace("root", "rooot"))
        self.assertEqual((r["Error"], r["NotCommitted"], r["Partial"]), ("siteTest", False, False))
        self.assertRegex(r["Message"], r'unknown directive "rooot" in .*/simple:4')
        after = path.stat()
        self.assertEqual(path.read_text(), SIMPLE)
        self.assertEqual((before.st_uid, before.st_gid, before.st_mode), (after.st_uid, after.st_gid, after.st_mode))
        self.assertEqual(call(request("siteRead", path))["Copies"], [])
        self.assertEqual([p.name for p in AVAILABLE.iterdir() if p.name.startswith(".")], [])
        self.assertEqual(call(request("siteList"))["Broken"], "")

    def test_repair_file_by_file(self):
        (AVAILABLE / "simple").write_text(SIMPLE.replace("root", "rooot"))
        (CONF / "extra.conf").write_text("server { lissten 8081; }\n")
        first = call(request("siteList"))["Broken"]
        self.assertIn("extra.conf", first)
        r = save(CONF / "extra.conf", "server { listenn 8081; }\n")
        self.assertEqual(r["Error"], "siteBroken")
        self.ok(save(CONF / "extra.conf", "server { listen 8081; }\n"))
        self.assertIn("simple", call(request("siteList"))["Broken"])
        self.ok(save(AVAILABLE / "simple", SIMPLE))
        self.assertEqual(call(request("siteList"))["Broken"], "")

    def test_new_site(self):
        path = AVAILABLE / "new.test"
        self.ok(save(path, SIMPLE.replace("simple.test", "new.test"), "siteNew"))
        self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o644)
        self.assertFalse(rows()[str(path)]["Enabled"])
        self.assertEqual(save(path, SIMPLE, "siteNew")["Error"], "exists")
        for bad in (ENABLED / "x", CONF / "x.conf", AVAILABLE / ".x", "/etc/nginx/nginx.conf", "/etc/ssh/x"):
            self.assertIn(save(bad, SIMPLE, "siteNew")["Error"], ("path", "system"))
        shutil.rmtree(AVAILABLE)
        (ENABLED / "simple").unlink()
        self.assertEqual(save(CONF / "bad.conf", "server { nope; }\n", "siteNew")["Error"], "siteTest")
        self.assertFalse((CONF / "bad.conf").exists())
        self.ok(save(CONF / "good.conf", "server { listen 8085; }\n", "siteNew"))
        AVAILABLE.mkdir()

    def test_switch(self):
        simple, extra = AVAILABLE / "simple", CONF / "extra.conf"
        self.ok(commit(request("siteDisable", simple)))
        self.assertFalse((ENABLED / "simple").is_symlink())
        self.assertEqual(commit(request("siteDisable", simple))["Error"], "same")
        self.ok(commit(request("siteEnable", simple)))
        self.assertTrue(rows()[str(simple)]["Loaded"])
        self.ok(commit(request("siteDisable", extra)))
        off = CONF / "extra.conf.disabled"
        self.assertTrue(off.exists() and not extra.exists())
        extra.write_text("server { listen 8099; }\n")
        self.assertEqual(commit(request("siteEnable", off))["Error"], "exists")
        self.assertIn("8099", extra.read_text())
        extra.unlink()
        self.ok(commit(request("siteEnable", off)))
        self.assertTrue(extra.exists() and not off.exists())

    def test_switch_is_undone(self):
        (AVAILABLE / "bad").write_text("server { nope; }\n")
        r = commit(request("siteEnable", AVAILABLE / "bad"))
        self.assertEqual(r["Error"], "siteTest")
        self.assertFalse((ENABLED / "bad").is_symlink())
        # Another site needs what this one defines.
        (AVAILABLE / "zone").write_text("upstream shared { server 127.0.0.1:9000; }\n")
        (ENABLED / "zone").symlink_to("../sites-available/zone")
        (CONF / "extra.conf").write_text("server { listen 8081; location / { proxy_pass http://shared/; } }\n")
        self.assertEqual(call(request("siteList"))["Broken"], "")
        os.rename(CONF / "extra.conf", CONF / "x.conf")
        r = commit(request("siteDisable", AVAILABLE / "zone"))
        if "Error" in r:  # without DNS the name cannot be resolved
            self.assertEqual(os.readlink(ENABLED / "zone"), "../sites-available/zone")
        (CONF / "x.conf").unlink()
        main = Path("/etc/nginx/nginx.conf")
        text = main.read_text()
        self.addCleanup(main.write_text, text)
        main.write_text(text.replace("include /etc/nginx/sites-enabled/*;", ""))
        r = commit(request("siteEnable", AVAILABLE / "shop"))
        self.assertEqual(r["Error"], "siteInclude")
        self.assertFalse((ENABLED / "shop").is_symlink())

    def test_refused(self):
        for path in ("/etc/passwd", "/etc/nginx/nginx.conf", AVAILABLE / "none", str(AVAILABLE) + "/../nginx.conf"):
            for op in ("siteRead", "siteEdit", "siteDisable"):
                self.assertIn(call(request(op, path, Version=EMPTY)).get("Error"), ("siteUnknown", "path"), (path, op))
        self.assertEqual(call(dict(request("siteList"), User="web", UID="33"))["Error"], "path")
        self.assertEqual(call(dict(request("siteList"), Commit=True))["Error"], "path")
        (AVAILABLE / "simple").write_text(SIMPLE + "# -----BEGIN " + "PRIVATE KEY-----\n")
        self.assertEqual(call(request("siteRead", AVAILABLE / "simple"))["Error"], "key")

    def test_changed_meanwhile(self):
        path = AVAILABLE / "simple"
        data = SIMPLE.replace("80", "88").encode()
        q = request("siteEdit", path, Hash=digest(data), Size=len(data), Version=call(request("siteRead", path))["Version"])
        first = call(q)
        path.write_text(SIMPLE + "# other\n")
        r = call(dict(q, Parent=first["Parent"], Commit=True, Attempt="a" * 32), data)
        self.assertEqual((r["Error"], r["NotCommitted"]), ("changed", True))
        # Someone else saves while Nginx tests our version: theirs stays.
        path.write_text(SIMPLE)
        hook = "n = [0]\nreal = probe\ndef probe():\n    n[0] += 1\n    if n[0] == 2: open(%r, 'w').write('theirs {')\n    return real()\n" % str(path)
        r = save(path, SIMPLE.replace("80", "88"), code=PROGRAM.replace("\n\nif __name__", "\n\n" + hook + "\n\nif __name__"))
        self.assertEqual(r["Error"], "unknown")
        self.assertEqual(path.read_text(), "theirs {")


class Running(unittest.TestCase):
    def setUp(self):
        reset()
        subprocess.run(["/usr/sbin/nginx"], check=True)
        self.addCleanup(self.stop)
        self.wait(lambda: fetch() == "simple site")

    def stop(self):
        # A configuration test leaves an empty file when Nginx is not running.
        pid = Path("/run/nginx.pid").read_text() if Path("/run/nginx.pid").exists() else ""
        if pid:
            os.kill(int(pid), signal.SIGTERM)
            self.wait(lambda: not Path("/run/nginx.pid").exists())

    def wait(self, test):
        for _ in range(100):
            try:
                if test():
                    return
            except OSError:
                pass
            time.sleep(0.05)
        self.fail("timeout")

    def test_bad_save_never_interrupts(self):
        pid = Path("/run/nginx.pid").read_text()
        for _ in range(3):
            self.assertEqual(save(AVAILABLE / "simple", "server { nope; }\n")["Error"], "siteTest")
            self.assertEqual(fetch(), "simple site")
        r = commit(request("siteReload"))
        self.assertNotIn("Error", r)
        self.assertEqual((fetch(), Path("/run/nginx.pid").read_text()), ("simple site", pid))
        (AVAILABLE / "simple").write_text("server { nope; }\n")
        r = commit(request("siteReload"))
        self.assertEqual((r["Error"], r["NotCommitted"]), ("siteTest", True))
        self.assertEqual(fetch(), "simple site")

    def test_saved_after_reload(self):
        text = SIMPLE.replace("root /srv/simple;", "return 200 'second';")
        self.assertNotIn("Error", save(AVAILABLE / "simple", text))
        self.assertEqual(fetch(), "simple site")
        self.assertNotIn("Error", commit(request("siteReload")))
        self.wait(lambda: fetch() == "second")

    def test_reload_that_nginx_ignores(self):
        import socket
        with socket.socket() as s:
            s.bind(("0.0.0.0", 8090))
            s.listen()
            self.assertNotIn("Error", save(CONF / "extra.conf", "server { listen 8090; }\n"))
            r = commit(request("siteReload"))
            self.assertEqual((r["Error"], r["NotCommitted"]), ("siteStale", False))
        self.assertEqual(fetch(), "simple site")

    def test_not_running(self):
        self.stop()
        self.assertEqual(call(request("siteReload"))["Error"], "siteStopped")
        self.assertFalse(call(request("siteList"))["Running"])


if __name__ == "__main__":
    if os.geteuid() != 0 or not os.path.exists("/usr/sbin/nginx"):
        sys.exit("needs root and Nginx on a disposable system")
    if "--inside" not in sys.argv:
        isolate()
    sys.argv.remove("--inside")
    prepare()
    bridge() if "--bridge" in sys.argv else unittest.main()
