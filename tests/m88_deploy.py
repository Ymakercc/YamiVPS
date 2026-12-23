"""Synthetic Linux tests. Never access Docker, a user profile or a real port."""
import copy
import json
import os
from pathlib import Path
import runpy
import sys
import unittest
from unittest.mock import patch, Mock

assert os.getuid() != 0
module = runpy.run_path(str(Path(__file__).resolve().parents[1]/"cmd/yamivps/scripts/docker_deploy.py"))
g = module["handle"].__globals__
plugin = sys.argv[1] if len(sys.argv) == 2 and sys.argv[1] != "--bridge" else ""
base = "example/demo@sha256:"+"b"*64
identity = "sha256:"+"c"*64
owner = "a"*64
vol = "yv-demo"
service = dict(Name="web", Image=base, Volume=vol, Host=8080, Target=8000)


class Engine:
    def __init__(self):
        self.volumes = {vol: dict(Name=vol, Labels={g["OWNER"]: owner, g["REQUEST"]: "1"*32},
                                  Scope="local", Driver="local", Options={}, Mountpoint="/fixture")}
        self.images = [base, g["HELPER"]]
        self.cfg = {}
        self.containers = {}
        self.writes = []
        self.fail = ""

    def __call__(self, path, data=None):
        if data is not None:
            self.writes.append(path)
        if path == "/version":
            return dict(Os="linux", Version="28.2.2")
        if path == "/info":
            return dict(ID="test")
        if path == "/images/json":
            return [dict(RepoDigests=self.images, Id=identity)]
        if path == "/volumes":
            return dict(Volumes=list(self.volumes.values()))
        if path.startswith("/volumes/") and not data:
            return self.volumes[path.split("/")[-1]]
        if path == "/containers/json?all=1":
            return [dict(Id=x["Id"], Names=[x["Name"]], Labels=x["Config"]["Labels"], Ports=[],
                         Mounts=x["Mounts"]) for x in self.containers.values()]
        if path == "/images/"+identity+"/json":
            return dict(Id=identity, RepoDigests=self.images, Config=self.cfg)
        if path.startswith("/images/create?"):
            assert "docker.io%2Fdemo" in path and "tag=sha256%3A" in path
            self.images.append("demo@sha256:"+"e"*64)
            return {}
        if path.startswith("/containers/create?"):
            cid = "%064x" % (len(self.containers)+1)
            h = copy.deepcopy(data["HostConfig"])
            mounts = []
            for m in h["Mounts"]:
                opts = m["VolumeOptions"]
                assert opts["NoCopy"]
                if "Labels" in opts:
                    assert opts["DriverConfig"]["Name"] == "local"
                    v = dict(Name=m["Source"], Labels=opts["Labels"].copy(), Scope="local", Driver="local",
                             Options={}, Mountpoint="/fixture")
                    self.volumes.setdefault(m["Source"],v)
                    if self.fail=="replaced":
                        self.volumes[m["Source"]]["Labels"][g["INIT"]] = "f"*32
                mounts.append(dict(Type="volume", Name=m["Source"], Driver="local", Source="/fixture", Destination="/data", RW=True))
            self.containers[cid] = dict(Id=cid, Name="/"+path.split("=")[1], Image=identity,
                Config=copy.deepcopy(data), State=dict(Status="created"), HostConfig=h, Mounts=mounts,
                NetworkSettings=dict(Ports=copy.deepcopy(h.get("PortBindings",{}))))
            if "Entrypoint" in data:
                self.containers[cid]["State"]["Running"] = False
                if self.fail == "caps":
                    h["CapAdd"] = ["OTHER"]
            if self.fail=="shared" and mounts:
                self.containers["e"*64] = dict(self.containers[cid], Id="e"*64)
            if self.fail=="volume":
                self.volumes[vol]["Options"] = {"bad": True}
            if self.fail=="policy":
                h["Privileged"] = True
            if self.fail=="timeout":
                raise TimeoutError
            return dict(Id=cid)
        if path.startswith("/containers/"):
            x = self.containers[path.split("/")[2]]
            if path.endswith("/start"):
                if "Entrypoint" in x["Config"]:
                    code = int(self.fail == "init" or self.fail == "probe" and x["Config"]["User"]!="0:0")
                    x["State"].update(Status="exited", ExitCode=code, OOMKilled=False, Error="")
                    if self.fail=="lost":
                        raise TimeoutError
                    return {}
                x["State"]["Status"] = "running"
                if self.fail=="ports":
                    x["NetworkSettings"]["Ports"] = {}
                return {}
            if data is g["REMOVE_JOB"]:
                assert x["State"]["Status"] == "exited" and x["State"]["ExitCode"] == 0
                if self.fail=="cleanup":
                    raise TimeoutError
                del self.containers[x["Id"]]
                return {}
            return x
        raise AssertionError(path)


def invoke(engine, q, port=None):
    with patch.dict(g, engine=engine, available_port=lambda p: None, check_path=lambda *a: None,
                    normalize=lambda doc, project: doc["services"]), patch.object(os, "geteuid", return_value=0), \
            patch.object(sys, "argv", ["helper", str(port or q["ServerPort"])]):
        return g["handle"](q)


def request(op="deployOne", name="demo", ref="", rows=None):
    d = dict(Op=op, Name=name, Image=ref, Services=copy.deepcopy([service] if rows is None else rows))
    return dict(Deployment=d, Op=op, Binding=owner, ServerPort=2222, User="root", UID="0", ID="4"*32, Commit=False)


class TestDeploy(unittest.TestCase):
    def setUp(self):
        self.e = Engine()

    def prepare(self, q):
        v = invoke(self.e, q)
        self.assertIn("Hash", v)
        self.assertFalse(self.e.writes)
        return dict(q, **v, Attempt="5"*32, Commit=True)

    def test_engine_request(self):
        http = Mock()
        reply = http.return_value.getresponse.return_value
        reply.status = 204
        reply.read.return_value = b""
        with patch.dict(g, Local=http, check_path=lambda *a: None):
            path = "/containers/"+"a"*64+"/start"
            g["engine"](path,{})
            self.assertEqual(http.return_value.request.call_args.args[:3],("POST","/v1.48"+path,b""))
            g["engine"]("/volumes/create", {"Name":"yv-demo"})
            self.assertEqual(http.return_value.request.call_args.args[:3],
                             ("POST","/v1.48/volumes/create",b'{"Name":"yv-demo"}'))

    def test_inventory(self):
        self.assertEqual(invoke(self.e, request("deployList","",rows=[])),dict(Images=sorted([base,g["HELPER"]]), Volumes=[vol]))
        self.e.volumes[vol]["Labels"][g["OWNER"]] = "x"
        self.assertEqual(invoke(self.e, request("deployList","",rows=[]))["Volumes"], [])

    def test_create(self):
        q = self.prepare(request())
        self.assertIn("Version", invoke(self.e, q))
        self.assertEqual(len(self.e.writes), 2)
        self.assertTrue(invoke(self.e, q)["NotCommitted"])
        self.assertEqual(len(self.e.writes), 2)

    def test_volume_and_image(self):
        q = self.prepare(request("deployVolume","new",rows=[]))
        self.assertIn("Version", invoke(self.e, q))
        self.e.writes.clear()
        q = self.prepare(request("deployPull","","demo@sha256:"+"e"*64,[]))
        self.assertIn("Version", invoke(self.e, q))

    def test_helper_contract(self):
        q = self.prepare(request("deployVolume","safe",rows=[]))
        result = invoke(self.e, q)
        self.assertIn("Version", result)
        self.assertEqual(len(self.e.writes),6)
        self.assertFalse(self.e.containers)
        self.assertTrue(invoke(self.e,q)["NotCommitted"])
        self.assertEqual(len(self.e.writes),6)
        self.assertIn("yv-safe", invoke(self.e,request("deployList","",rows=[]))["Volumes"])
        for first in (True,False):
            j = g["job_spec"](identity,"yv-safe",{},first)
            self.assertEqual(j["User"], "0:0" if first else "65532:65532")
            h=j["HostConfig"]
            self.assertEqual(h["CapDrop"],["ALL"])
            self.assertEqual(h["CapAdd"],["CHOWN"] if first else [])
            self.assertTrue(h["ReadonlyRootfs"] and h["Mounts"][0]["VolumeOptions"]["NoCopy"])
            self.assertEqual(h["NetworkMode"],"none")
            self.assertEqual(h["SecurityOpt"],["no-new-privileges:true"])

    def test_missing_helper_and_capacity(self):
        d = request("deployVolume","new",rows=[])
        self.e.images.remove(g["HELPER"])
        self.assertEqual(invoke(self.e,d)["Error"],"deployHelper")
        self.assertFalse(self.e.writes)
        self.e = Engine()
        q = self.prepare(d)
        self.e.images.clear()
        self.assertTrue(invoke(self.e,q)["NotCommitted"])
        self.assertFalse(self.e.writes)
        self.e = Engine()
        for i in range(255):
            self.e.volumes[str(i)] = dict(self.e.volumes[vol],Name=str(i))
        self.assertEqual(invoke(self.e,d)["Error"],"deployLimit")
        self.assertFalse(self.e.writes)
        self.e = Engine()
        for i in range(255):
            self.e.containers[str(i)]=dict(Id=str(i), Name="/dummy", Config=dict(Labels={}),Mounts=[])
        self.assertEqual(invoke(self.e,d)["Error"],"deployLimit")
        self.assertFalse(self.e.writes)

    def test_init_interrupted(self):
        for mode,starts in [("replaced",0),("caps",0),("shared",0),("init",1),("probe",2),("lost",1),("cleanup",2)]:
            with self.subTest(mode=mode):
                self.e = Engine()
                before = copy.deepcopy(self.e.volumes[vol])
                self.e.fail = mode
                q = self.prepare(request("deployVolume","new",rows=[]))
                self.assertEqual(invoke(self.e,q), {"Error":"unknown"})
                self.assertEqual(sum(p.endswith("/start") for p in self.e.writes), starts)
                self.assertEqual(self.e.volumes[vol],before)
                self.assertNotIn("yv-new",invoke(self.e,request("deployList","",rows=[]))["Volumes"])
                self.assertTrue(invoke(self.e,q)["NotCommitted"])

    def test_policy(self):
        for change in [dict(Target=22), dict(Target=2222),dict(Host=2222), dict(Host=80),
                       dict(Image="demo:latest"),dict(Volume="/home"), dict(Name="demo/x")]:
            self.assertIn("Error", invoke(self.e, request(rows=[dict(service,**change)])))
        self.assertIn("Error", invoke(self.e, request(), 22))
        for cfg in [dict(ExposedPorts={"22/tcp":{}}),dict(Volumes={"/extra":{}}),dict(Labels={"custom":"label"})]:
            self.e.cfg = cfg
            self.assertIn("Error", invoke(self.e, request()))
        self.assertFalse(self.e.writes)

    def test_stale(self):
        q = self.prepare(request())
        self.e.volumes[vol]["Labels"][g["REQUEST"]] = "6"*32
        self.assertTrue(invoke(self.e, q)["NotCommitted"])
        self.assertFalse(self.e.writes)

    def test_interruptions(self):
        for mode in ["policy", "ports", "volume", "shared", "timeout"]:
            self.e = Engine()
            self.e.fail = mode
            q = self.prepare(request("deployStack",rows=[service,dict(service,Name="worker",Host=0,Target=0,Volume="")]))
            self.assertEqual(invoke(self.e, q), {"Error":"unknown"})
            self.assertEqual(sum(p.endswith("/start") for p in self.e.writes), int(mode=="ports"))

    @unittest.skipUnless(plugin, "pass isolated Compose executable path")
    def test_real_compose(self):
        doc = g["manifest"](request("deployStack", rows=[service, dict(service,Name="worker",Host=0,Target=0,Volume="")])["Deployment"])
        parsed = g["normalize"](doc,"yv-demo",plugin)
        self.assertEqual(sorted(parsed),["web","worker"])


if __name__ == "__main__":
    if "--bridge" in sys.argv:
        engine = Engine()
        for line in sys.stdin:
            q = json.loads(line)
            print(json.dumps(invoke(engine, q)))
    else:
        unittest.main(argv=["fixture"], verbosity=2)
