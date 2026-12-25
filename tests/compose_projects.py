"""Disposable Linux only, as root, with a real Docker Engine and Compose v2.

Images are built here from the local BusyBox image, so no registry is needed.
Every container, volume and network of this test has the prefix yvtest.
"""
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import unittest

SCRIPTS = Path(__file__).resolve().parents[1] / "cmd/yamivps/scripts"
GUARD = '\n\nif __name__ == "__main__":\n'
OPS, COMPOSE = ((SCRIPTS / n).read_text(encoding="utf-8") for n in ("managed_ops.py", "compose_projects.py"))
PROGRAM = OPS[:OPS.rindex(GUARD)] + "\n\n" + COMPOSE
BASE = os.environ.get("YAMI_BUSYBOX", "busybox:1.36")
NAME = "yvtest"
FILE = """services:
  web:
    image: yvtest-web:${TAG}
    depends_on: [db]
    ports: ["18099:80"]
    restart: unless-stopped
    stop_grace_period: 1s
  db:
    image: yvtest-db:1
    environment: {PASSWORD: "${DB_PASSWORD}"}
    volumes:
      - data:/data
      - ./conf:/conf:ro
volumes:
  data:
"""


def docker(*args, **kw):
    done = subprocess.run(["docker", *args], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, **kw)
    assert done.returncode == 0, done.stdout.decode()
    return done.stdout.decode().strip()


def build(tag, command):
    docker("build", "-q", "-t", tag, "-", input=("FROM %s\nCMD %s\n" % (BASE, json.dumps(["sh", "-c", command]))).encode())


def request(op, project=NAME, **kw):
    q = dict(Op=op, Project=project, Path="", User="root", UID="0", ID=secrets.token_hex(16), Parent="", Version="", Hash="",
             Size=0, Commit=False, ServerPort=22, Pull=False)
    q.update(kw)
    return q


def raw(data, code=PROGRAM, ssh="10.0.0.1 5 10.0.0.2 22"):
    return subprocess.run([sys.executable, "-I", "-S", "-B", "-c", code, ssh], input=data, stdout=subprocess.PIPE, timeout=100).stdout


def call(q, body=b"", **kw):
    return json.loads(raw(json.dumps(q).encode() + b"\n" + body, **kw))


def commit(q, **kw):
    first = call(q, **kw)
    if "Error" in first:
        return first
    q = dict(q, **{k: first[k] for k in ("Parent", "Hash", "Size", "Version")}, Commit=True, Attempt="a" * 32)
    reply = call(q, **kw)
    assert reply.pop("Attempt") == "a" * 32
    return reply


def project():
    found = [p for p in call(request("composeList"))["Projects"] if p["Name"] == NAME]
    return found[0] if found else None


def ids():
    return docker("ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project=" + NAME).split()


def clean():
    if ids():
        docker("rm", "-f", *ids())
    for v in docker("volume", "ls", "-q", "--filter", "name=" + NAME).split():
        docker("volume", "rm", v)
    for n in docker("network", "ls", "-q", "--filter", "name=" + NAME).split():
        docker("network", "rm", n)


class Projects(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        for tag in ("1", "2"):
            build("yvtest-web:" + tag, "echo %s > index.html; exec httpd -f -p 80" % tag)
        build("yvtest-web:bad", "exit 7")
        build("yvtest-db:1", "[ -e /data/row ] || echo first > /data/row; trap 'exit 0' TERM; while :; do sleep 1; done")

    def setUp(self):
        clean()
        self.addCleanup(clean)
        self.folder = Path("/srv") / (NAME + "-" + secrets.token_hex(3))
        self.addCleanup(shutil.rmtree, self.folder)
        (self.folder / "conf").mkdir(parents=True)
        self.file, self.env = self.folder / "compose.yml", self.folder / ".env"
        self.file.write_text(FILE)
        self.env.write_text("TAG=1\nDB_PASSWORD=made-up-value\n")

    def up(self, *extra):
        subprocess.run(["docker", "compose", "-p", NAME, "--project-directory", str(self.folder), *extra, "up", "-d"], check=True,
                       cwd=self.folder, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    def row(self):
        return docker("exec", NAME + "-db-1", "cat", "/data/row")

    def ok(self, reply):
        self.assertNotIn("Error", reply)
        self.assertEqual(set(reply), {"Parent", "Hash", "Size", "Version"})

    def test_list(self):
        self.up()
        p = project()
        self.assertEqual((p["Folder"], p["Files"], p["Env"], p["Update"], p["Reason"]),
                         (str(self.folder), [str(self.file)], [str(self.env)], "", ""))
        self.assertEqual([(c["Service"], c["State"]) for c in p["Containers"]], [("db", "running"), ("web", "running")])
        self.assertEqual(p["Actions"], ["composeStop", "composeRestart"])
        self.assertNotIn("made-up-value", json.dumps(call(request("composeList"))) + json.dumps(call(request("composeUpdate"))))

    def test_whole_project(self):
        self.up()
        before = ids()
        for op, state in (("composeStop", "exited"), ("composeStart", "running"), ("composeRestart", "running")):
            self.ok(commit(request(op)))
            self.assertEqual({c["State"] for c in project()["Containers"]}, {state}, op)
        self.assertEqual(sorted(before), sorted(ids()))
        self.assertEqual(call(request("composeStart"))["Error"], "changed")

    def test_update_keeps_data(self):
        self.up()
        docker("exec", NAME + "-db-1", "sh", "-c", "echo kept > /data/row")
        self.env.write_text("TAG=2\nDB_PASSWORD=another-value\n")
        p = call(request("composeUpdate"))
        self.assertEqual([(s["Service"], s["Before"], s["Image"], s["Change"]) for s in p["Steps"]],
                         [("db", "yvtest-db:1", "yvtest-db:1", "config"), ("web", "yvtest-web:1", "yvtest-web:2", "config")])
        self.assertEqual((p["Mounts"], p["Left"], p["Warnings"]), ([], [], []))
        self.ok(commit(request("composeUpdate")))
        self.assertEqual(self.row(), "kept")
        self.assertEqual(docker("exec", NAME + "-web-1", "cat", "/index.html"), "2")
        self.assertEqual([s["Change"] for s in call(request("composeUpdate"))["Steps"]], ["", ""])

    def test_syntax_error_touches_nothing(self):
        self.up()
        before = ids(), docker("inspect", "-f", "{{.State.StartedAt}}", *ids())
        good = self.file.read_bytes()
        for bad in (FILE.replace("services:", "services"), FILE.replace("image: yvtest-db:1", "imagee: x"), FILE.replace("data:/data", "nope:/data")):
            r = call(request("composeCheck", Path=str(self.file)), bad.encode())
            self.assertEqual(r["Error"], "composeSyntax")
            self.assertTrue(r["Message"])
            self.assertEqual(self.file.read_bytes(), good)
            self.file.write_text(bad)
            self.assertEqual(call(request("composeUpdate"))["Error"], "composeSyntax")
            self.file.write_bytes(good)
        self.assertEqual(before, (ids(), docker("inspect", "-f", "{{.State.StartedAt}}", *ids())))

    def test_check(self):
        self.up()
        self.assertEqual(call(request("composeCheck", Path=str(self.file)), FILE.encode()), {"Warnings": []})
        self.assertEqual(call(request("composeCheck", Path=str(self.env)), b"DB_PASSWORD=x\n"), {"Warnings": ["TAG"]})
        self.assertEqual(call(request("composeCheck", Path=str(self.env)), b"A='open\n")["Error"], "composeSyntax")
        self.assertEqual(call(request("composeCheck", Path="/etc/passwd"), b"x")["Error"], "composeFiles")

    def test_warns_about_moved_data(self):
        self.up()
        self.file.write_text(FILE.replace("  data:\n", "  data:\n    name: yvtest_other\n").replace("./conf", "./conf2"))
        p = call(request("composeUpdate"))
        self.assertEqual(p["Mounts"], [["db", "/conf", str(self.folder / "conf"), str(self.folder / "conf2")],
                                       ["db", "/data", "volume yvtest_data", "volume yvtest_other"]])
        self.file.write_text(FILE.replace("  data:\n", "  data:\n    labels: {a: b}\n"))
        docker("exec", NAME + "-db-1", "sh", "-c", "echo kept > /data/row")
        commit(request("composeUpdate"))
        self.assertEqual(docker("run", "--rm", "-v", "yvtest_data:/d", "yvtest-db:1", "cat", "/d/row"), "kept")

    def test_same_project_keeps_its_version(self):
        self.up()  # The database has a folder and a volume, which Docker lists in random order.
        self.assertEqual(len({call(request("composeStop"))["Version"] for _ in range(12)}), 1)

    def test_failures_are_reported(self):
        self.up()
        self.env.write_text("TAG=none\nDB_PASSWORD=x\n")
        before = ids()
        r = commit(request("composeUpdate", Pull=True))
        self.assertEqual((r["Error"], r["NotCommitted"]), ("composePull", True))
        self.assertEqual(before, ids())
        self.env.write_text("TAG=bad\nDB_PASSWORD=x\n")
        r = commit(request("composeUpdate"))
        self.assertEqual((r["Error"], r["NotCommitted"]), ("composeState", False))
        self.assertIn(NAME + "-web-1", r["Message"])

    def test_changed_after_review(self):
        self.up()
        first = call(request("composeUpdate"))
        self.env.write_text("TAG=2\nDB_PASSWORD=x\n")
        r = call(request("composeUpdate", Commit=True, Attempt="a" * 32, **{k: first[k] for k in ("Parent", "Hash", "Size", "Version")}))
        self.assertEqual((r["Error"], r["NotCommitted"]), ("changed", True))
        self.assertEqual(docker("exec", NAME + "-web-1", "cat", "/index.html"), "1")

    def test_ssh_port(self):
        self.up()
        r = [p for p in call(request("composeList"), ssh="10.0.0.1 5 10.0.0.2 18099")["Projects"] if p["Name"] == NAME][0]
        self.assertEqual((r["Reason"], r["Update"], r["Actions"]), ("port", "composePort", []))
        self.file.write_text(FILE.replace("18099:80", "22:80"))
        self.assertEqual(call(request("composeUpdate"))["Error"], "composePort")

    def test_several_files_and_missing(self):
        other = self.folder / "prod.yml"
        other.write_text("services:\n  web:\n    environment: {MODE: prod}\n")
        self.up("-f", str(self.file), "-f", str(other))
        p = project()
        self.assertEqual(p["Files"], [str(self.file), str(other)])
        self.assertEqual([s["Change"] for s in call(request("composeUpdate"))["Steps"]], ["", ""])
        self.assertEqual(call(request("composeCheck", Path=str(other)), b"services: {web: {environment: 5}}")["Error"], "composeSyntax")
        other.unlink()
        self.assertEqual(project()["Update"], "composeFiles")
        self.ok(commit(request("composeStop")))

    def test_home_is_the_owners(self):
        self.file.write_text(FILE.replace("./conf:", "${HOME}/yvtest-conf:"))
        os.chown(self.folder, 65534, 65534)
        subprocess.run(["docker", "compose", "-p", NAME, "up", "-d"], check=True, cwd=self.folder, stderr=subprocess.DEVNULL,
                       env=dict(PATH="/usr/bin:/bin", HOME="/nonexistent"))
        self.addCleanup(shutil.rmtree, "/nonexistent", True)
        p = call(request("composeUpdate"))
        self.assertEqual((p["Mounts"], [s["Change"] for s in p["Steps"]]), ([], ["", ""]))


def bridge():
    Projects.setUpClass()
    test = Projects("test_list")
    test.setUp()
    test.up()
    try:
        while True:
            size = sys.stdin.buffer.read(4)
            if len(size) < 4:
                return
            data = sys.stdin.buffer.read(int.from_bytes(size, "big"))
            reply = raw(data)
            sys.stdout.buffer.write(len(reply).to_bytes(4, "big") + reply)
            sys.stdout.buffer.flush()
    finally:
        test.doCleanups()


if __name__ == "__main__":
    if os.geteuid() != 0 or not os.path.exists("/run/docker.sock"):
        sys.exit("needs root and Docker on a disposable system")
    bridge() if "--bridge" in sys.argv else unittest.main()
