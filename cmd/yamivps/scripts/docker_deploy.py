"""YamiVPS constrained Docker deployment. stdin JSON only, no user shell or YAML."""
import hashlib
import http.client
import json
import os
import re
import socket
import stat
import subprocess
import sys
import time
import urllib.parse

SOCK = "/run/docker.sock"
PLUGIN = "/usr/libexec/docker/cli-plugins/docker-compose"
HEX = r"[0-9a-f]{64}"
KEY = r"[a-z][a-z0-9-]{0,23}"
VOLUME = "yv-" + KEY
IMAGE = r"(?:[a-z0-9]+(?:[-_][a-z0-9]+)*/)?[a-z0-9]+(?:[-_][a-z0-9]+)*@sha256:" + HEX
REQUEST = "io.yamivps.request"
OWNER = "io.yamivps.owner"
PROJECT = "io.yamivps.project"
LIMIT = 4 << 20
HELPER = "busybox@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028"
INIT = "io.yamivps.initialization"
REMOVE_JOB = object()


class Denied(Exception):
    pass


def need(ok, reason="deployInvalid"):
    if not ok:
        raise Denied(reason)


def encode(obj):
    return json.dumps(obj, sort_keys=True, separators=(",", ":")).encode()


def sha(obj):
    return hashlib.sha256(encode(obj)).hexdigest()


def image(ref):
    return not ref.startswith("library/") and len(ref) <= 160 and re.fullmatch(IMAGE, ref) and not ref.startswith("localhost/")


def check_path(path, kind):
    while path != "/":
        info = os.lstat(path)
        need(info.st_uid == 0 and kind(info.st_mode) and not info.st_mode & (2 if kind == stat.S_ISSOCK else 18), "deployEngine")
        path, kind = os.path.dirname(path), stat.S_ISDIR


class Local(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(self.timeout)
        self.sock.connect(SOCK)


def engine(path, data=None):
    check_path(SOCK, stat.S_ISSOCK)
    pull = path.startswith("/images/create?")
    conn = Local("localhost", timeout=150 if pull else 10)
    try:
        if data is REMOVE_JOB:
            need(re.fullmatch("/containers/"+HEX, path))
            conn.request("DELETE", "/v1.48"+path)
        else:
            conn.request("GET" if data is None else "POST", "/v1.48"+path,
                         None if data is None else b"" if path.endswith("/start") or pull else encode(data),
                         {"Content-Type": "application/json"})
        r = conn.getresponse()
        need(r.status in (200, 201, 204), "deployEngine")
        raw = r.read(LIMIT+1)
        need(len(raw) <= LIMIT, "deployLimit")
        if pull:
            need(raw.strip() and all("error" not in json.loads(line) for line in raw.splitlines()))
            return
        return json.loads(raw) if raw else {}
    finally:
        conn.close()


def volume_identity(item, owner):
    return (re.fullmatch(VOLUME, item["Name"]) and (item.get("Labels") or {}).get(OWNER) == owner
            and re.fullmatch("[0-9a-f]{32}", item["Labels"].get(REQUEST, ""))
            and item["Driver"] == "local" and not item.get("Options") and item["Scope"] == "local")


def inventory(owner):
    ver = engine("/version")
    need(ver["Os"] == "linux" and int(ver["Version"].split(".")[0]) >= 28, "deployEngine")
    daemon = engine("/info")
    images = {}
    for item in engine("/images/json"):
        for ref in item.get("RepoDigests") or []:
            if image(ref):
                need(ref not in images or images[ref] == item["Id"])
                images[ref] = item["Id"]
    vols = {}
    available = set()
    result = engine("/volumes")
    need(not result.get("Warnings"), "deployEngine")
    for item in result["Volumes"] or []:
        name = item["Name"]
        vols[name] = sha(item)
        if volume_identity(item, owner):
            available.add(name)
    rows = engine("/containers/json?all=1")
    need(max(len(images), len(vols), len(rows)) <= 256, "deployLimit")
    names, ports, projects = set(), set(), set()
    for item in rows:
        names.update(n.lstrip("/") for n in item["Names"])
        labels = item.get("Labels") or {}
        projects.update([labels.get(PROJECT), labels.get("com.docker.compose.project")])
        ports.update(p.get("PublicPort") for p in item["Ports"] or [])
        available.difference_update(m.get("Name") for m in item["Mounts"] or [])
    return (daemon["ID"], images, vols, available, names, ports, projects, len(rows))


def manifest(d):
    doc = {"services": {}}
    for row in d["Services"]:
        service = dict(image=row["Image"], container_name="yv-"+d["Name"]+"-"+row["Name"],
                       network_mode="bridge", user="65532:65532", mem_limit="256m",
                       cpus=0.5, pids_limit=128, read_only=True, cap_drop=["ALL"],
                       security_opt=["no-new-privileges:true"], pull_policy="never",
                       logging={"driver": "local", "options": {"max-size": "10m", "max-file": "2"}})
        if row["Host"]:
            service["ports"] = ["127.0.0.1:%d:%d" % (row["Host"], row["Target"])]
        vol = row["Volume"]
        if vol:
            doc.setdefault("volumes", {})[vol] = {"external": True, "name": vol}
            service["volumes"] = [{"type": "volume", "source": vol, "target": "/data", "volume": {"nocopy": True}}]
        doc["services"][row["Name"]] = service
    return doc


def normalize(doc, project, path=PLUGIN):
    # Run the system Compose parser only. No build, pull, up, external files or .env.
    args = [path, "--project-directory", "/", "--env-file", "/dev/null", "-p", project,
            "-f", "-", "config", "--format", "json"]
    env = dict(PATH="/usr/bin:/bin", HOME="/dev/null", DOCKER_CONFIG="/dev/null",
               DOCKER_HOST="unix:///run/docker.sock", COMPOSE_DISABLE_ENV_FILE="1")
    proc = subprocess.run(args, input=encode(doc), stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                          cwd="/", env=env, timeout=8)
    need(not proc.returncode and len(proc.stdout) <= 65536, "deployCompose")
    normalized = json.loads(proc.stdout)
    need(normalized["name"] == project and normalized["services"].keys() == doc["services"].keys())
    for name, raw in doc["services"].items():
        v = normalized["services"][name]
        for key in ("image", "container_name", "user", "read_only", "cap_drop", "network_mode",
                    "cpus", "pids_limit", "security_opt", "pull_policy", "logging"):
            need(v[key] == raw[key], "deployCompose")
        need(int(v["mem_limit"]) == 268435456)
        need(len(v.get("ports", [])) == len(raw.get("ports", [])))
        for p in v.get("ports", []):
            need(p["protocol"] == "tcp" and raw["ports"] == ["127.0.0.1:%s:%d" % (p["published"], p["target"])]
                 and p["host_ip"] == "127.0.0.1")
        need(len(v.get("volumes", [])) == len(raw.get("volumes", [])))
        for mount in v.get("volumes", []):
            need(all(mount[k] == x for k, x in raw["volumes"][0].items()))
    return normalized["services"]


def available_port(port):
    with socket.socket() as sock:
        try:
            sock.bind(("127.0.0.1", port))
        except OSError:
            raise Denied("deployPort")


def plan(q):
    d, owner = q["Deployment"], q["Binding"]
    op, name, items = d["Op"], d["Name"], d["Services"] or []
    need(op == q["Op"] and re.fullmatch(HEX, owner) and type(q["ServerPort"]) is int and 0 < q["ServerPort"] <= 65535)
    need(op in ("deployList", "deployPull", "deployVolume", "deployOne", "deployStack"))
    daemon, images, vols, idle, names, ports, projects, count = inventory(owner)
    if op == "deployList":
        return {"Images": sorted(images), "Volumes": sorted(idle)}, []
    prefix = "yv-"+name
    state = [owner, daemon, q["ServerPort"], d]
    specs = []
    if op == "deployPull":
        need(image(d["Image"]) and not name and not items)
        need(d["Image"] not in images, "exists")
    elif op == "deployVolume":
        need(re.fullmatch(KEY, name) and not items and not d["Image"])
        need(prefix not in vols, "exists")
        need(len(vols) < 256 and count <= 254, "deployLimit")
        specs = init_image(images)
        state.extend([HELPER, specs, PREPARE, PROBE])
    else:
        need(re.fullmatch(KEY, name) and not d["Image"] and 1 <= len(items) <= (1 if op == "deployOne" else 4))
        need(prefix not in projects, "exists")
        need(len(sys.argv) == 2 and sys.argv[1] == str(q["ServerPort"]), "deployPort")
        for row in items:
            key, ref, port, target, vol = (row[k] for k in ("Name", "Image", "Host", "Target", "Volume"))
            need(re.fullmatch(KEY, key) and image(ref))
            cname = prefix+"-"+key
            need(cname not in names, "exists")
            names.add(cname)
            need(ref in images and re.fullmatch("sha256:"+HEX, images[ref]), "changed")
            info = engine("/images/"+images[ref]+"/json")
            cfg = info["Config"]
            need(info["Id"] == images[ref] and ref in info["RepoDigests"])
            need(not cfg.get("Volumes") or vol and list(cfg["Volumes"]) == ["/data"], "deployImage")
            need(all(k.startswith("org.opencontainers.image.") or k == "maintainer"
                     for k in cfg.get("Labels") or {}), "deployImage")
            for exposed in cfg.get("ExposedPorts") or {}:
                need(int(exposed.split("/")[0]) not in (22, q["ServerPort"]), "deployPort")
            state.append(info["Id"])
            need(type(port) is int and type(target) is int)
            if port or target:
                need(1024 <= port <= 65535 and 1 <= target <= 65535 and target not in (22, q["ServerPort"])
                     and port != q["ServerPort"] and port not in ports, "deployPort")
                available_port(port)
                ports.add(port)
            if vol:
                need(vol in idle, "deployVolume")
                idle.remove(vol)
                state.append(vols[vol])
        doc = manifest(d)
        if op == "deployStack":
            check_path(PLUGIN, stat.S_ISREG)
            specs = normalize(doc, prefix)
        else:
            specs = doc["services"]
        for row in items:
            specs[row["Name"]]["_id"] = images[row["Image"]]
            if row["Volume"]:
                specs[row["Name"]]["_volume"] = vols[row["Volume"]]
        state.append(specs)
    return {"Parent": sha(state), "Hash": hashlib.sha256(encode(d)).hexdigest(), "Size": len(encode(d))}, specs


def container_config(row, spec, owner, project, pinned):
    ports, mounts = {}, []
    if row["Host"]:
        ports[str(row["Target"])+"/tcp"] = [{"HostIp": "127.0.0.1", "HostPort": str(row["Host"])}]
    if row["Volume"]:
        mounts = [dict(Type="volume", Source=row["Volume"], Target="/data", ReadOnly=False, VolumeOptions={"NoCopy": True})]
    # Translate only the reviewed subset. Never forward free-form Engine fields.
    host = dict(NetworkMode=spec["network_mode"], CapDrop=spec["cap_drop"], SecurityOpt=spec["security_opt"],
                ReadonlyRootfs=spec["read_only"], Memory=268435456, MemorySwap=268435456, NanoCpus=500000000,
                PidsLimit=spec["pids_limit"], PortBindings=ports, Mounts=mounts, IpcMode="private",
                LogConfig=dict(Type="local", Config=spec["logging"]["options"]))
    return dict(Image=pinned, User=spec["user"], Labels={OWNER: owner, PROJECT: project},
                ExposedPorts={k: {} for k in ports}, HostConfig=host)


def inspect(cid, name, want, stamp, running):
    x = engine("/containers/"+cid+"/json")
    host, cfg, h = x["HostConfig"], x["Config"], want["HostConfig"]
    need(x["Id"] == cid and x["Name"] == "/"+name and x["Image"] == want["Image"])
    need(x["State"]["Status"] == ("running" if running else "created"))
    need(cfg["User"] == want["User"] and all(cfg["Labels"].get(k) == v for k, v in want["Labels"].items()))
    for k in ("NetworkMode", "CapDrop", "SecurityOpt", "ReadonlyRootfs", "Memory", "MemorySwap", "NanoCpus", "PidsLimit", "IpcMode", "LogConfig"):
        need(host[k] == h[k])
    need(not any(host.get(k) for k in ("Privileged", "CapAdd", "Devices", "DeviceRequests", "PidMode",
                                       "Binds", "VolumesFrom", "PublishAllPorts", "ExtraHosts", "UTSMode")))
    need((host["PortBindings"] or {}) == h["PortBindings"] and len(x["Mounts"]) == len(h["Mounts"]))
    if h["Mounts"]:
        need(len(host["Mounts"]) == 1 and host["Mounts"][0]["VolumeOptions"]["NoCopy"] is True)
    for m in x["Mounts"]:
        need(m["Type"] == "volume" and m["Name"] == h["Mounts"][0]["Source"] and m["Destination"] == "/data"
             and m["RW"] and m["Driver"] == "local")
        v = engine("/volumes/"+m["Name"])
        need(sha(v) == stamp and volume_identity(v, want["Labels"][OWNER]) and m["Source"] == v["Mountpoint"])
        rows = engine("/containers/json?all=1")
        users = [c["Id"] for c in rows if any(b.get("Name") == m["Name"] for b in c["Mounts"] or [])]
        need(users == [cid])
    if running:
        need({k: v for k, v in (x["NetworkSettings"]["Ports"] or {}).items() if v} == h["PortBindings"])


# Only these two fixed programs may run. No paths, arguments or bytes from
# the renderer, volumes or image metadata are interpolated into shell source.
PREPARE = """set -eu
test "$(id -u)" = 0
test "$(stat -c %u:%g:%a /data)" = 0:0:755
entries=$(find /data -mindepth 1 -maxdepth 1 -print)
test -z "$entries"
chmod 0700 /data
chown 65532:65532 /data
test "$(stat -c %u:%g:%a /data)" = 65532:65532:700
"""
PROBE = """set -eu
test "$(id -u):$(id -g)" = 65532:65532
test "$(stat -c %u:%g:%a /data)" = 65532:65532:700
entries=$(find /data -mindepth 1 -maxdepth 1 -print)
test -z "$entries"
umask 077
f=$(mktemp /data/.yv-check.XXXXXXXXXX)
printf 'yv-volume-check' > "$f"
test "$(cat "$f")" = yv-volume-check
rm "$f"
entries=$(find /data -mindepth 1 -maxdepth 1 -print)
test -z "$entries"
"""


def init_image(images):
    pinned = images.get(HELPER)
    need(pinned and re.fullmatch("sha256:"+HEX, pinned), "deployHelper")
    info = engine("/images/"+pinned+"/json")
    need(info["Id"] == pinned and HELPER in info["RepoDigests"] and not info["Config"].get("Volumes"),
         "deployHelper")
    return pinned


def job_spec(image_id, volume, labels, prepare):
    # Attach a named volume at create time. NoCopy is mandatory even before
    # checking the fresh labels, since Docker can return an existing name.
    options = {"NoCopy": True}
    if prepare:
        options.update(Labels=labels, DriverConfig={"Name": "local"})
    mount = dict(Type="volume", Source=volume, Target="/data", VolumeOptions=options)
    host = dict(NetworkMode="none", IpcMode="private", ReadonlyRootfs=True,
                CapDrop=["ALL"], CapAdd=["CHOWN"] if prepare else [],
                SecurityOpt=["no-new-privileges:true"], Mounts=[mount],
                Memory=64 << 20, MemorySwap=64 << 20, NanoCpus=250000000,
                PidsLimit=32, LogConfig={"Type": "none"}, RestartPolicy={"Name": "no"})
    return dict(Image=image_id, User="0:0" if prepare else "65532:65532",
                Entrypoint=["/bin/sh", "-ec"], Cmd=[PREPARE if prepare else PROBE],
                Healthcheck={"Test": ["NONE"]}, Labels=labels, HostConfig=host)


def job_check(job, expected, users, stamp=None):
    cid, name, spec = job
    x = engine("/containers/"+cid+"/json")
    c, h, requested = x["Config"], x["HostConfig"], spec["HostConfig"]
    need(x["Id"] == cid and x["Name"] == "/"+name and x["Image"] == spec["Image"])
    need(x["State"]["Status"] == expected and not x["State"]["Running"])
    if expected == "exited":
        need(x["State"]["ExitCode"] == 0 and not x["State"]["OOMKilled"] and not x["State"]["Error"])
    need(all(c[k] == spec[k] for k in ("User", "Entrypoint", "Cmd")))
    need(c["Healthcheck"]["Test"] == ["NONE"] and c["Labels"] == spec["Labels"])
    for key in ("CapDrop", "SecurityOpt", "NetworkMode", "IpcMode", "ReadonlyRootfs",
                "Memory", "MemorySwap", "NanoCpus", "PidsLimit"):
        need(h[key] == requested[key])
    need((h.get("CapAdd") or []) == requested["CapAdd"] and h["RestartPolicy"]["Name"] == "no")
    need(not any(h.get(k) for k in ("Privileged", "Devices", "DeviceRequests", "PidMode", "Binds",
                                    "VolumesFrom", "PublishAllPorts", "ExtraHosts", "UTSMode", "PortBindings",
                                    "AutoRemove", "Tmpfs")))
    need(len(x["Mounts"]) == len(h["Mounts"]) == 1 and h["Mounts"][0]["VolumeOptions"]["NoCopy"] is True)
    m = x["Mounts"][0]
    vol = requested["Mounts"][0]["Source"]
    need(m["Type"] == "volume" and m["Name"] == vol and m["Driver"] == "local"
         and m["Destination"] == "/data" and m["RW"])
    v = engine("/volumes/"+vol)
    need(v["Name"] == vol and volume_identity(v, spec["Labels"][OWNER])
         and v["Labels"] == spec["Labels"] and v["Mountpoint"] == m["Source"])
    need(stamp is None or sha(v) == stamp)
    refs = [row["Id"] for row in engine("/containers/json?all=1")
            if any(b.get("Name") == vol for b in row["Mounts"] or [])]
    need(sorted(refs) == sorted(users))
    return sha(v)


def initialize(q, image_id, write):
    volume = "yv-"+q["Deployment"]["Name"]
    # Generate an unpredictable receipt here, not from the preview or frontend.
    labels = {OWNER: q["Binding"], REQUEST: q["ID"], INIT: os.urandom(16).hex()}
    active = []

    def create(phase, prepare):
        spec = job_spec(image_id, volume, labels, prepare)
        name = "yv-init-"+phase+"-"+q["Attempt"]
        out = write("/containers/create?name="+name, spec)
        need(re.fullmatch(HEX, out["Id"]) and not out.get("Warnings") and out["Id"] not in active)
        active.append(out["Id"])
        return out["Id"], name, spec

    def run(job, stamp):
        job_check(job, "created", active, stamp)
        write("/containers/"+job[0]+"/start", {})
        end = time.monotonic()+8
        while time.monotonic() < end:
            state = engine("/containers/"+job[0]+"/json")["State"]["Status"]
            if state == "exited":
                job_check(job, "exited", active, stamp)
                return
            need(state == "running")
            time.sleep(.1)
        raise Denied("deployVolume")

    def release(job, stamp):
        job_check(job, "exited", active, stamp)
        write("/containers/"+job[0], REMOVE_JOB)
        active.remove(job[0])

    first = create("owner", True)
    stamp = job_check(first, "created", active)
    run(first, stamp)
    # Keep the volume referenced until both checks have succeeded. An
    # interrupted job stays unavailable, with no automatic retry or deletion.
    second = create("verify", False)
    run(second, stamp)
    release(first, stamp)
    release(second, stamp)
    _, _, volumes, idle, *_ = inventory(q["Binding"])
    need(volume in idle and volumes[volume] == stamp)
    return stamp


def execute(q, specs, deadline):
    def write(path, data):
        need(time.monotonic() < deadline)
        return engine(path, data)

    d, owner = q["Deployment"], q["Binding"]
    project = "yv-"+d["Name"]
    if q["Op"] == "deployVolume":
        return initialize(q, specs, write)
    if q["Op"] == "deployPull":
        repo, ref = d["Image"].split("@")
        query = urllib.parse.urlencode(dict(fromImage="docker.io/"+repo, tag=ref))
        write("/images/create?"+query, {})
        need(d["Image"] in inventory(owner)[1])
        return sha(d["Image"])
    made = []
    for row in d["Services"]:
        spec = specs[row["Name"]]
        name = spec["container_name"]
        want = container_config(row, spec, owner, project, spec["image"])
        result = write("/containers/create?name="+name, want)
        need(re.fullmatch(HEX, result["Id"]) and not result.get("Warnings"))
        want["Image"] = spec["_id"]
        made.append((result["Id"], name, want, spec.get("_volume")))
    for entry in made:
        inspect(*entry, False)
    for entry in made:
        inspect(*entry, False)
        write("/containers/"+entry[0]+"/start", {})
        inspect(*entry, True)
    for entry in made:
        inspect(*entry, True)
    return sha(made)


def handle(q):
    deadline = time.monotonic()+45
    writing = False
    try:
        need(os.geteuid() == 0 and q["UID"] == "0" and q["User"] == "root")
        need(re.fullmatch("[0-9a-f]{32}", q["ID"]))
        view, specs = plan(q)
        if not q["Commit"]:
            return view
        need(q["Op"] != "deployList" and re.fullmatch("[0-9a-f]{32}", q["Attempt"]))
        need(all(view[k] == q[k] for k in ("Parent", "Hash", "Size")), "changed")
        writing = True
        version = execute(q, specs, deadline)
        return dict(view, Version=version, Attempt=q["Attempt"])
    except Exception as exc:
        if writing:
            return {"Error": "unknown"}
        reason = str(exc) if isinstance(exc, Denied) else "deployEngine"
        if q.get("Commit"):
            return dict(NotCommitted=True, Error=reason, Attempt=q.get("Attempt"), Partial=False)
        return {"Error": reason}


if __name__ == "__main__":
    print(json.dumps(handle(json.loads(sys.stdin.buffer.readline(16001)))))
