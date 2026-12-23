"""Only synthetic records. Never reads real network tables or starts a tool."""
import io
import json
import os
import pwd
import runpy
import subprocess
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch, Mock
from contextlib import nullcontext

mod = runpy.run_path(str(Path(__file__).resolve().parents[1]/"cmd/yamivps/scripts/managed_inspect.py"))
inspect = mod["inspect"]
worker = inspect.__globals__
Refused = mod["Refused"]


def fixture(name, skip):
    return iter({
        "dev": ["eth0: 123 0 1 0 0 0 0 0 456 0 2 0 0 0 0 0"],
        "tcp": ["0: 00000000:0016 00000000:0000 0A 0 0 0 0 0 999",
                "1: 00000000:0134 01020304:0045 01 0 0 0 0 0 987"],
        "tcp6": ["0: 00000000000000000000000001000000:01BB 0 0A 0 0 0 0 0 123"],
        "udp": ["0: 0100007F:0035 0 07 0 0 0 0 0 12"],
        "udp6": []
    }[name])


def nft():
    return [{"chain": dict(family="inet", table="filter", name="input", hook="input", policy="drop")}] + [
        {"rule": dict(family="inet", table="filter", chain="input", comment="PRIVATE", expr=[{action: None}])}
        for action in ("accept", "drop", "reject", "jump")]


def request(kind):
    return dict(User="root", UID="0", Kind=kind, Mode="inspect", Target="", Binding="", Version="", Action="", Minutes=0)


class Check(unittest.TestCase):
    def setUp(self):
        self.reads = []
        self.popen = Mock(side_effect=AssertionError("no process allowed"))
        for p in (patch.object(os, "geteuid", return_value=0),
                  patch.object(pwd, "getpwuid", return_value=SimpleNamespace(pw_name="root")),
                  patch.object(subprocess, "Popen", self.popen),
                  patch.object(os, "scandir", side_effect=PermissionError),
                  patch.dict(worker, table=fixture, ruleset=nft)):
            p.start()
            self.addCleanup(p.stop)

    def test_reject_before_read(self):
        calls = Mock(side_effect=AssertionError("must not query"))
        with patch.dict(worker["READERS"], {k:calls for k in worker["READERS"]}):
            for change in (dict(User="test"), dict(UID="1"), dict(Kind="reboot"), dict(Kind="apply"),
                           dict(Action="allow"), dict(Mode="commit"), dict(Target="22"), dict(Command="any"),
                           dict(Kind="firewall\n"), dict(Version="ticket"), dict(Minutes=15)):
                with self.assertRaises(Refused):
                    inspect({**request("firewall"), **change})
        calls.assert_not_called()
        self.popen.assert_not_called()

    def test_interfaces(self):
        row = inspect(request("interfaces"))["Snapshot"]["Interfaces"][0]
        self.assertEqual(row, dict(Name="eth0", Received="123", Sent="456", RxErrors="1", TxErrors="2"))

    def test_missing_owner_does_not_hide_listener(self):
        rows = inspect(request("listeners"))["Snapshot"]["Sockets"]
        self.assertEqual([row["Address"] for row in rows], ["0.0.0.0","::1","127.0.0.1"])
        self.assertEqual([row["Port"] for row in rows], [22,443,53])
        self.assertTrue(all(set(r)=={"Protocol","Address","Port"} for r in rows))

    def test_visible_owner(self):
        def scan(path):
            if path=="/proc":
                return nullcontext([SimpleNamespace(name="789", path="/proc/789")])
            self.assertEqual(path, "/proc/789/fd")
            return nullcontext([SimpleNamespace(path="fake")])
        with patch.object(os,"scandir",side_effect=scan), patch.object(os,"readlink",return_value="socket:[999]"), \
             patch("builtins.open",return_value=io.BytesIO(b"sshd\n")) as opened:
            rows = inspect(request("listeners"))["Snapshot"]["Sockets"]
            opened.assert_called_once_with("/proc/789/comm","rb")
            self.assertEqual((rows[0]["Process"],rows[0]["Pid"]),("sshd",789))
            self.assertNotIn("link", str(rows))

    def test_partial_and_missing(self):
        def part(name, skip):
            if name.endswith("6"):
                raise PermissionError
            return fixture(name,skip)
        with patch.dict(worker,table=part):
            self.assertTrue(inspect(request("listeners"))["Snapshot"]["Partial"])
        with patch.dict(worker,table=Mock(side_effect=PermissionError)):
            with self.assertRaisesRegex(Refused,"unavailable"):
                inspect(request("listeners"))

    def test_nft_summary(self):
        snap = inspect(request("firewall"))["Snapshot"]
        chain = snap["Chains"][0]
        self.assertEqual((chain["Rules"],chain["Accept"],chain["Drop"],chain["Reject"]),(4,1,1,1))
        self.assertNotIn("PRIVATE",str(snap))
        self.assertNotIn("expr",str(snap))

    def test_fixed_nft_invocation(self):
        worker0 = runpy.run_path(str(Path(__file__).resolve().parents[1]/"cmd/yamivps/scripts/managed_inspect.py"))
        with self.assertRaises(AssertionError):
            worker0["ruleset"]()
        self.assertEqual(self.popen.call_args.args, (["/usr/sbin/nft", "-j", "-n", "list", "ruleset"],))
        self.assertFalse(self.popen.call_args.kwargs.get("shell"))
        self.assertEqual(self.popen.call_args.kwargs["stdin"], subprocess.DEVNULL)

    def test_bounds_and_unsafe_identifiers(self):
        unsafe = nft()
        unsafe[0]["chain"]["name"] = "input\u202e"
        with patch.dict(worker,ruleset=lambda:unsafe):
            snap=inspect(request("firewall"))["Snapshot"]
            self.assertEqual(snap["Chains"],[])
            self.assertTrue(snap["Partial"])
        with patch.dict(worker,ruleset=lambda:[{}]*8193):
            with self.assertRaisesRegex(Refused,"limit"):
                inspect(request("firewall"))
        with patch.dict(worker,table=lambda *_: iter(list(fixture("dev",2))*129)):
            snap=inspect(request("interfaces"))["Snapshot"]
            self.assertTrue(snap["Partial"])
            self.assertEqual(len(snap["Interfaces"]),128)


if __name__ == "__main__":
    if sys.argv[1:]==["--bridge"]:
        instance = Check()
        instance.setUp()
        try:
            for line in sys.stdin.buffer:
                print(json.dumps(inspect(json.loads(line))),flush=True)
        finally:
            instance.doCleanups()
    else:
        unittest.main(verbosity=2)
