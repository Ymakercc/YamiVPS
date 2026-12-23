"""Synthetic objects only. Never invoke the host's service manager, Docker, or signal a real PID."""
import json
import os
import sys
from pathlib import Path
import runpy
import signal
import subprocess
import unittest
from unittest.mock import patch, Mock

script = Path(__file__).resolve().parents[1] / "cmd/yamivps/scripts/managed_ops.py"
ops = runpy.run_path(str(script))
worker = ops["execute"].__globals__
Reject = ops["Reject"]


class Operations(unittest.TestCase):
    def setUp(self):
        self.calls = []
        self.boot = "b"*36
        self.meta = dict(Id="app.service", Names="app.service", ActiveState="active", SubState="running",
                         LoadState="loaded", NeedDaemonReload="no", StateChangeTimestampMonotonic="150",
                         InvocationID="a"*32, CanStart="yes", CanStop="yes", CanReload="yes",
                         FragmentPath="/etc/systemd/system/app.service", UnitFileState="enabled",
                         Result="success", ReloadResult="success", DropInPaths="", OnFailure="", OnSuccess="",
                         FailureAction="none", SuccessAction="none", StartLimitAction="none", PropagatesStopTo="",
                         ConsistsOf="", BoundBy="", RequiredBy="", Conflicts="")
        self.cid = "a"*64
        self.server = "server-1"
        self.state = "running"
        self.start = "first"
        self.health = "healthy"
        self.mount = ""
        self.live = self.config = json.dumps({"80/tcp":[{"HostPort":"8080"}]})
        self.random_ports = "false"
        self.sent = []
        for p in (patch.dict(os.environ, SSH_CONNECTION="127.0.0.1 1234 127.0.0.1 2222"),
                  patch.object(subprocess, "Popen", side_effect=AssertionError("external command")),
                  patch.object(signal, "pidfd_send_signal", side_effect=lambda *a: self.sent.append(a), create=True),
                  patch.object(os, "pidfd_open", return_value=201, create=True),
                  patch.object(os, "geteuid", return_value=0),
                  patch.dict(worker, run=self.run_fake, single_install=lambda _: True, config_version=lambda _: ["version1"], daemon=lambda: self.server,
                             timespec=lambda: self.boot, started=False, checked=False)):
            p.start()
            self.addCleanup(p.stop)

    def run_fake(self, args, **kwargs):
        self.calls.append(args)
        if args[0].endswith("systemctl"):
            if "show" in args:
                return "\n".join(k+"="+v for k,v in self.meta.items())
            if "list-units" in args or "list-unit-files" in args:
                return "app.service loaded active running"
            return ""
        if args[0].endswith("journalctl"):
            return "-- No entries --"
        if "ls" in args:
            return self.cid
        if "stats" in args:
            return self.cid+"|2.7%|3 MiB / 128 MiB"
        if "inspect" in args:
            return "|".join([self.cid,"/app",self.state,self.start,"-",self.health,"nginx:stable",
                             "false","bridge","","","0",self.mount,"0",self.live,self.config,self.random_ports])
        if "restart" in args:
            self.start = "second"
        return ""

    def request(self, kind="services", target="app.service"):
        return dict(User="root", UID="0", Kind=kind, Mode="list", Action="", Target="", Minutes=15, SSHPort=2222)

    def plan(self, kind="services", action="restart"):
        q = self.request(kind)
        row = ops["execute"](q)["Rows"][0]
        q.update(Mode="commit", Action=action, Binding=row["Binding"], Version=row["Version"], Target=row["Target"])
        return q

    def count(self, verb):
        return sum(verb in args for args in self.calls)

    def test_template_instance_and_partial_inventory(self):
        self.assertIsNone(ops["UNIT"].fullmatch("getty@.service"))
        for name in ("getty@tty1.service", "a@b@.service"):
            self.assertTrue(ops["UNIT"].fullmatch(name))
        def fetch(keys):
            if "bad" in keys:
                raise Reject("denied")
            return [{"Target": k} for k in keys]
        rows, partial = ops["inventory"](["app", "bad", "worker"], 3, fetch, "")
        self.assertTrue(partial)
        self.assertEqual([r["Target"] for r in rows], ["app", "worker"])
        failed = Mock(side_effect=Reject("changed"))
        with self.assertRaisesRegex(Reject, "inventory"):
            ops["inventory"](list(range(80)), 80, failed, "")
        self.assertLessEqual(failed.call_count, 17)
        failed.reset_mock()
        with self.assertRaisesRegex(Reject, "changed"):
            ops["inventory"](["app"], 80, failed, "app")
        self.assertEqual(failed.call_count, 1)

    def test_incomplete_protection_and_generation(self):
        for key in ("DropInPaths", "FailureAction", "OnSuccess", "RequiredBy", "Names"):
            incomplete = self.meta.copy()
            del incomplete[key]
            self.assertFalse(ops["service"](incomplete, self.boot)["Actions"])
        for value in ("", "malformed", "0"*32):
            self.assertEqual(ops["service"](dict(self.meta, InvocationID=value,
                             ActiveEnterTimestampMonotonic="0"), self.boot)["Generation"], "0"*64)

    def test_two_observations_single_submission(self):
        for change, expected in (({}, "verified"), ({"ActiveState":"failed"}, "failed"),
                                 ({"ActiveState":"activating"}, "unverified"),
                                 ({"InvocationID":"c"*32}, "unverified")):
            self.meta.update(InvocationID="a"*32, ActiveState="active")
            q = self.plan()
            self.calls.clear()
            def run(args, **kw):
                if "restart" in args:
                    self.meta.update(InvocationID="b"*32)
                return self.run_fake(args, **kw)
            with patch.dict(worker, run=run), patch.object(worker["time"], "sleep",
                    side_effect=lambda _: self.meta.update(change)):
                reply = ops["execute"](q)
            self.assertEqual(reply["Result"], expected)
            self.assertEqual(self.count("restart"), 1)

    def test_second_service_read_failure_never_resubmits(self):
        q = self.plan()
        self.calls.clear()
        def run(args, **kw):
            if "restart" in args:
                self.meta.update(InvocationID="c"*32)
            if "show" in args and self.count("show") == 2:
                raise Reject("denied")
            return self.run_fake(args, **kw)
        with patch.dict(worker, run=run), patch.object(worker["time"], "sleep"):
            with self.assertRaisesRegex(Reject, "denied"):
                ops["execute"](q)
            self.assertTrue(worker["checked"])
        self.assertEqual(self.count("restart"), 1)

    def test_container_optional_health(self):
        for health, state, expected in (("none","running","none"), ("unknown","created","pending"),
                                         ("unknown","running","unknown"), ("starting","running","starting")):
            self.health, self.state = health, state
            row = ops["execute"](self.request("docker"))["Rows"][0]
            self.assertEqual(row["Health"], expected)
            if expected == "unknown":
                self.assertFalse(row["Actions"])

    def test_system_and_network_aliases_are_read_only(self):
        self.meta["Conflicts"] = "shutdown.target"
        self.assertTrue(ops["service"](self.meta,self.boot)["Actions"])
        for alias in ("reboot", "poweroff", "shutdown", "hibernate", "nft", "ip6tables", "netfilter-persistent"):
            self.meta["Names"] = "app.service "+alias+".service"
            row = ops["service"](self.meta,self.boot)
            self.assertEqual(row["Reason"],"protected")
            self.assertFalse(row["Actions"])
        self.assertFalse(self.calls)

    def test_install_policy(self):
        real_install = runpy.run_path(str(script))["single_install"]
        for directive,expected in (("WantedBy=multi-user.target",True),
                                   ("WantedBy=multi-user.target\\nAlso=other.service",False),
                                   ("Alias=sshd.service",False), ("WantedBy=custom.target",False)):
            with patch.dict(real_install.__globals__,read=lambda *_: "[Install]\n"+directive.replace("\\n","\n")):
                self.assertEqual(real_install(["fixture"]),expected)

    def test_daemon_changed_before_submission(self):
        q=self.plan("docker")
        with patch.dict(worker,daemon=Mock(side_effect=[self.server, "new-server"])):
            with self.assertRaises(Reject):
                ops["execute"](q)
        self.assertFalse(self.count("restart"))

    def test_reused_unit(self):
        q = self.plan()
        self.meta["InvocationID"] = "new"
        with self.assertRaises(Reject):
            ops["execute"](q)
        self.assertEqual(self.count("restart"),0)

    def test_service_alias_and_dependency(self):
        for key, value in (("Names","app.service ssh.service"), ("RequiredBy","NetworkManager.service"),
                           ("OnFailure","cleanup.service"), ("NeedDaemonReload","yes")):
            with patch.dict(self.meta,{key:value}):
                with self.assertRaises(Reject):
                    ops["execute"](self.plan())
        self.assertFalse(self.count("restart"))

    def test_recheck_not_exit_status(self):
        result = ops["execute"](self.plan())
        self.assertEqual(result["Result"],"unverified")
        self.assertEqual(self.count("restart"),1)
        result = ops["execute"](self.plan(action="stop"))
        self.assertEqual(result["Result"],"failed")
        self.assertEqual(self.count("stop"),1)
        self.assertEqual(ops["execute"](self.plan(action="reload"))["Result"],"verified")
        self.assertEqual(ops["execute"](self.plan(action="disable"))["Result"],"failed")

    def test_boundary(self):
        q = self.plan()
        for key,value in (("Action","delete"),("Target","--all"),("Target","a.service;demo"),
                          ("User","viewer"),("Kind","firewall"),("Target","*.service")):
            with self.assertRaises(Reject):
                ops["execute"](dict(q,**{key:value}))
        self.assertEqual(self.count("restart"),0)

    def test_log_is_explicit(self):
        q = self.plan()
        self.assertFalse(any("journalctl" in args[0] for args in self.calls))
        q.update(Mode="logs",Action="")
        self.assertEqual(ops["execute"](q)["Log"],"")
        q["Minutes"]=0
        with self.assertRaises(Reject):
            ops["execute"](q)

    def test_ssh_port_guard(self):
        initial = self.live
        for port in ["22", "2222", "0", "65536", "", "bad"]:
            self.live = self.config = json.dumps({"80/tcp":[{"HostPort": port}]})
            with self.assertRaises(Reject):
                ops["execute"](self.plan("docker"))
        self.live = self.config = initial
        for unknown in ["null", "{}", "[]", "", "{", '{"2222/tcp":null}']:
            self.live = unknown
            self.assertFalse(ops["execute"](self.request("docker"))["Rows"][0]["Actions"])
        self.live = initial
        self.random_ports = "true"
        self.assertFalse(ops["execute"](self.request("docker"))["Rows"][0]["Actions"])
        self.random_ports = "false"
        with patch.dict(os.environ, SSH_CONNECTION="host 1 host 22"):
            self.assertFalse(ops["execute"](self.request("docker"))["Rows"][0]["Actions"])
        self.state, self.live = "exited", "{}"
        self.assertEqual(ops["execute"](self.request("docker"))["Rows"][0]["Actions"], ["start"])
        self.config = initial.replace("8080","2222")
        with self.assertRaises(Reject):
            ops["execute"](self.plan("docker","start"))
        self.assertEqual(self.count("start")+self.count("restart"),0)

    def test_changed_mapping_before_dispatch(self):
        q=self.plan("docker")
        def change(args, **kwargs):
            reply=self.run_fake(args, **kwargs)
            if "inspect" in args:
                self.config=self.config.replace("8080","2222")
            return reply
        with patch.dict(worker, run=change), self.assertRaises(Reject):
            ops["execute"](q)
        self.assertEqual(self.count("restart"),0)

    def test_container_replacement(self):
        q = self.plan("docker")
        self.cid = "b"*64
        with self.assertRaises(Reject):
            ops["execute"](q)
        self.cid = "a"*64
        self.server = "other"
        with self.assertRaises(Reject):
            ops["execute"](q)
        q["Target"]=q["Target"][:12]
        with self.assertRaises(Reject):
            ops["execute"](q)
        self.assertEqual(self.count("restart"),0)

    def test_container_limited_actions(self):
        self.mount = "bind"
        with self.assertRaises(Reject):
            ops["execute"](self.plan("docker"))
        self.mount = ""
        self.live = self.config = json.dumps({"80/tcp":[{"HostPort":"8080"}]})
        self.random_ports = "false"
        with self.assertRaises(Reject):
            ops["execute"](self.plan("docker","rm"))
        q = self.plan("docker")
        self.assertEqual(ops["execute"](q)["Result"],"verified")
        self.assertEqual(self.count("restart"),1)
        self.assertFalse(self.count("logs"))
        self.assertTrue(all("unix:///run/docker.sock" in a for a in self.calls))

    def test_unhealthy_container(self):
        self.health="unhealthy"
        self.assertEqual(ops["execute"](self.plan("docker"))["Result"],"failed")

    def test_pidfd(self):
        row=ops["record"]("997","example","S","id","version",["term"])
        handle=Mock()
        handle.poll.side_effect=[[],[(201,1)]]
        with patch.dict(ops["ADAPTER"],process=(ops["PID"],lambda *_:([row],False))),patch.object(ops["select"],"poll",return_value=handle):
            q=self.plan("process","term")
            with self.assertRaises(Reject):
                ops["execute"](dict(q,Version="reused"))
            self.assertFalse(self.sent)
            with patch.object(os,"pidfd_open",side_effect=PermissionError()):
                with self.assertRaises(PermissionError):
                    ops["execute"](q)
            self.assertFalse(self.sent)
            self.assertEqual(ops["execute"](q)["Result"],"verified")
            self.assertEqual(self.sent,[(201,signal.SIGTERM)])

    def test_protected_process(self):
        fields=["S","1","7","8"]+["0"]*20
        for name,uid,chain in (("sshd",1000,set()),("app",0,set()),("app",1000,{"123"})):
            with patch.dict(worker,procstat=lambda _:(name,fields)),patch.object(os,"stat",return_value=Mock(st_uid=uid)):
                r=ops["process"]("123",self.boot,chain,100,500,1000)
                self.assertFalse(r["Actions"])
                self.assertEqual(r["Reason"],"protected")


def bridge():
    # Fixed fake inventory, no arbitrary commands, host services, or real signals.
    instance = Operations()
    instance.setUp()
    try:
        row = ops["record"]("2311","worker","S","a"*64,"b"*64,["term"],UID="1001",Owner="viewer",Started=1700000000000)
        poller = Mock()
        poller.poll.side_effect = [[], [(201, 1)]]
        with patch.dict(ops["ADAPTER"], process=(ops["PID"], lambda *_: ([row], False))), \
                patch.object(ops["select"], "poll", return_value=poller):
            real_close = os.close
            def close_stub(fd):
                if fd != 201:
                    real_close(fd)
            hook = patch.object(os, "close", side_effect=close_stub)
            hook.start()
            instance.addCleanup(hook.stop)
            for line in sys.stdin.buffer:
                q=json.loads(line)
                assert q["UID"]=="0" and q["User"]=="root"
                worker.update(started=False, checked=False)
                if q["Kind"] == "docker":
                    assert 0 < q["SSHPort"] <= 65535
                    os.environ["SSH_CONNECTION"]="127.0.0.1 1234 127.0.0.1 "+str(q["SSHPort"])
                result=ops["execute"](q)
                if q["Mode"]=="commit" and q["Kind"]=="services":
                    instance.meta["InvocationID"]="next"
                    instance.meta["StateChangeTimestampMonotonic"]="180"
                print(json.dumps(result),flush=True)
    finally:
        instance.doCleanups()


if __name__ == "__main__":
    if sys.argv[1:]==["--bridge"]:
        bridge()
    else:
        unittest.main(verbosity=2)
