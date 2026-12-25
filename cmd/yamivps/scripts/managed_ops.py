"""Single fixed SSH request. Input is JSON, never shell text. Linux only.

compose_projects.py is appended to this file and uses the same container rules.
"""
import hashlib
import json
import os
import pwd
import re
import select
import selectors
import signal
import stat
import subprocess
import sys
import time
import unicodedata

UNIT = re.compile(r"(?![^@]+@\.service$)[A-Za-z0-9][A-Za-z0-9_.@-]{0,110}\.service")
NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,100}")
CID = re.compile(r"[a-f0-9]{64}")
PID = re.compile(r"[1-9][0-9]{0,6}")
CRITICAL = re.compile(r"(?:^|[_.@-])(?:reboot|shutdown|poweroff|halt|kexec|suspend|hibernate|nft|ip6tables|netfilter|firewalld|shorewall)(?:$|[_.@-])|ssh|dropbear|mosh|network|netplan|firewall|nftable|iptable|ufw|fail2ban|login|systemd|docker|containerd|dbus|sudo|polkit|dhcp|resolv|vpn|wireguard|tailscale|auditd|rsyslog|security|cloud-init|getty|^wg-|tun(nel)?|frpc|frps|zerotier|cloudflared|^init$|^sssd|^pam|^nscd|^route|^netd", re.I)
MAX = 400
ENV = dict(PATH="/usr/bin:/bin", LC_ALL="C", SYSTEMD_COLORS="0", HOME="/")
CTL = ["/usr/bin/systemctl", "--no-pager", "--no-ask-password"]
DOCKER = ["/usr/bin/docker", "--config", "/usr/share/empty", "--host", "unix:///run/docker.sock"]
PROPS = ("Id,Names,LoadState,ActiveState,SubState,UnitFileState,Result,CanStart,CanStop,"
         "CanReload,NeedDaemonReload,FragmentPath,DropInPaths,InvocationID,ActiveEnterTimestampMonotonic,"
         "StateChangeTimestampMonotonic,MainPID,PropagatesStopTo,ConsistsOf,BoundBy,RequiredBy,Conflicts,"
         "FailureAction,SuccessAction,StartLimitAction,OnFailure,OnSuccess,ReloadResult")
started = False
checked = False


class Reject(Exception):
    pass


def need(value, code="changed"):
    if not value:
        raise Reject(code)


def sha(*values):
    return hashlib.sha256(json.dumps(values, sort_keys=True).encode()).hexdigest()


def clean(value, cap=128):
    return "".join(c if not unicodedata.category(c).startswith("C") and c not in "\u2028\u2029"
                   else " " for c in str(value)[:cap])


def read(path, limit=8192):
    with open(path, "rb") as f:
        data = f.read(limit + 1)
    need(len(data) <= limit, "limit")
    return data.decode("utf-8", "strict").strip()


def run(args, timeout=6, cap=1048576, log=False):
    # Bound reads before decoding. Never expose command stderr to the desktop.
    deadline = time.monotonic() + timeout
    stream = subprocess.STDOUT if log else subprocess.DEVNULL
    with subprocess.Popen(args, shell=False, env=ENV, cwd="/", stdin=subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=stream) as child:
        try:
            data = bytearray()
            with selectors.DefaultSelector() as sel:
                sel.register(child.stdout, selectors.EVENT_READ)
                while True:
                    left = deadline - time.monotonic()
                    need(left > 0 and sel.select(left), "timeout")
                    block = os.read(child.stdout.fileno(), 32768)
                    if not block:
                        break
                    data.extend(block)
                    need(len(data) <= cap, "limit")
            code = child.wait(timeout=max(0.01, deadline-time.monotonic()))
            need(code == 0, "denied")
            return bytes(data).decode("utf-8", "replace").strip()
        finally:
            if child.poll() is None:
                child.kill()


def timespec():
    v = read("/proc/sys/kernel/random/boot_id", 64)
    need(re.fullmatch("[a-f0-9-]{36}", v), "unsupported")
    return v


def record(target, name, state, binding, version, actions, reason="", **fields):
    return dict(Target=target, Name=name, State=state, Binding=binding, Version=version,
                Actions=actions, Reason=reason, **fields)


def config_version(paths):
    result = []
    for path in paths:
        need(path.startswith(("/etc/systemd/system/", "/usr/lib/systemd/system/", "/lib/systemd/system/")), "protected")
        st = os.stat(path, follow_symlinks=False)
        need(stat.S_ISREG(st.st_mode) and not st.st_mode & 0o022 and st.st_uid == 0, "protected")
        result.append((path, st.st_dev, st.st_ino, st.st_mtime_ns, st.st_ctime_ns, st.st_size))
    return result


def single_install(paths):
    # Refuse install sections with additional units or nonstandard targets.
    # This feature is intentionally limited to uncomplicated service files.
    targets = []
    for path in paths:
        try:
            text = read(path, 65536)
        except (OSError, ValueError, Reject):
            return False
        install = False
        for line in text.splitlines():
            line = line.strip()
            if not line or line.startswith(("#", ";")):
                continue
            if line.endswith("\\"):
                return False
            if line.startswith("["):
                install = line == "[Install]"
            elif install:
                prop, sep, value = line.partition("=")
                if not sep or prop.strip() != "WantedBy":
                    return False
                targets += value.split()
    return bool(targets) and set(targets) <= {"multi-user.target", "graphical.target"}


def service(meta, boot, policy_check=False):
    name = meta["Id"]
    need(UNIT.fullmatch(name))
    state = meta.get("ActiveState", "unknown")
    policy = meta.get("UnitFileState", "") or "unknown"
    reason, actions, files = "", [], []
    dependencies = ("PropagatesStopTo", "ConsistsOf", "BoundBy", "RequiredBy", "Conflicts")
    if (not meta.get("Names") or name not in meta["Names"].split()
            or not all(k in meta for k in dependencies + ("OnFailure", "OnSuccess", "DropInPaths"))
            or any(CRITICAL.search(alias) for alias in meta["Names"].split())
            or any(CRITICAL.search(dep) for k in dependencies
                   for dep in meta.get(k, "").split() if k != "Conflicts" or dep != "shutdown.target")
            or any(meta.get(k) != "none" for k in ("FailureAction", "SuccessAction", "StartLimitAction"))
            or meta.get("OnFailure") or meta.get("OnSuccess")):
        reason = "protected"
    elif meta.get("LoadState") != "loaded" or meta.get("NeedDaemonReload") != "no" or not meta.get("StateChangeTimestampMonotonic"):
        reason = "unsupported"
    elif os.geteuid() != 0:
        reason = "denied"
    else:
        try:
            paths = [meta["FragmentPath"]] + meta.get("DropInPaths", "").split()
            files = config_version(paths)
        except (OSError, KeyError, Reject):
            reason = "protected"
    if not reason and state in ("active", "inactive", "failed"):
        if meta.get("CanStart") == "yes" and state != "active":
            actions.append("start")
        if meta.get("CanStop") == "yes" and state == "active":
            actions.append("stop")
        if meta.get("CanStart") == meta.get("CanStop") == "yes" and state in ("active", "failed"):
            actions.append("restart")
        if meta.get("CanReload") == "yes" and state == "active":
            actions.append("reload")
        if policy in ("enabled", "disabled") and "@" not in name and (not policy_check or single_install(paths)):
            actions.append("disable" if policy == "enabled" else "enable")
    invocation = meta.get("InvocationID", "")
    entered = meta.get("ActiveEnterTimestampMonotonic", "")
    known = ((re.fullmatch("[0-9a-fA-F]{32}", invocation) and int(invocation, 16) != 0)
             or (re.fullmatch("[1-9][0-9]{0,19}", entered) and int(entered) < 2**64-1))
    binding = sha(boot, name, files, sorted(meta.get("Names", "").split()))
    return record(name, name, state, binding, sha(binding, meta), actions, reason,
                  Policy=policy, Detail=clean(meta.get("SubState", "")), Health=clean(meta.get("Result", "")), Reload=clean(meta.get("ReloadResult", "")),
                  Generation=sha(invocation, entered) if known else "0"*64)


def inventory(keys, size, fetch, target):
    # Only split failed read-only batches. Never retry a target query or
    # publish a record from an incomplete/ambiguous batch.
    if target:
        rows = fetch([target])
        need(len(rows) == 1 and rows[0]["Target"] == target)
        return rows, False
    rows, partial = [], len(keys) > MAX
    budget = 16
    def collect(batch):
        nonlocal budget, partial
        try:
            found = fetch(batch)
            need(sorted(r["Target"] for r in found) == sorted(batch))
        except Reject as e:
            if str(e) not in ("denied", "changed", "unsupported"):
                raise
            if len(batch) == 1 or budget < 2:
                partial = True
                return
            budget -= 2
            mid = len(batch)//2
            collect(batch[:mid])
            collect(batch[mid:])
            return
        rows.extend(found)
    for i in range(0, min(MAX, len(keys)), size):
        collect(keys[i:min(i+size, MAX)])
    need(rows or not keys, "inventory")
    return rows, partial


def services(boot, target, policy_check=False):
    if target:
        need(UNIT.fullmatch(target))
        names = [target]
    else:
        raw = run(CTL+["--no-legend", "--plain", "--all", "--type=service", "list-units"])
        files = run(CTL+["--no-legend", "--type=service", "list-unit-files"])
        names = []
        for line in (raw+"\n"+files).splitlines():
            words = line.split()
            # Alias units are queried via the canonical unit and its Names.
            if len(words) >= 2 and words[1] == "alias":
                continue
            if words and UNIT.fullmatch(words[0]) and words[0] not in names:
                names.append(words[0])
    def fetch(batch):
        raw = run(CTL+["show", "--all", "--property="+PROPS, "--"]+batch)
        found = []
        for block in raw.split("\n\n"):
            kv = {}
            for line in block.splitlines():
                key, sep, value = line.partition("=")
                need(sep and key not in kv)
                kv[key] = value
            need(kv.get("Id") in batch and kv.get("ActiveState"))
            found.append(service(kv, boot, policy_check))
        return found
    return inventory(names, 80, fetch, target)


def procstat(pid):
    raw = read("/proc/"+pid+"/stat")
    end = raw.rfind(")")
    need(raw.startswith(pid+" (") and end > 0)
    values = raw[end+2:].split()
    need(len(values) >= 22)
    return raw[len(pid)+2:end], values


def ancestors():
    chain = set()
    pid = str(os.getpid())
    while pid != "0":
        need(pid not in chain and len(chain) < 128, "protected")
        chain.add(pid)
        pid = procstat(pid)[1][1]
    return chain


def process(pid, boot, chain, hz, uptime, epoch):
    name, values = procstat(pid)
    ticks = int(values[19])
    uid = os.stat("/proc/"+pid).st_uid
    try:
        user = pwd.getpwuid(uid).pw_name
    except KeyError:
        user = str(uid)
    reason = ""
    if (pid in chain or uid < 1000 or uid == 65534 or int(pid) < 3 or pid == values[3]
            or CRITICAL.search(name) or values[0] not in ("R", "S", "D", "T", "I")
            or not NAME.fullmatch(name)):
        reason = "protected"
    elif os.geteuid() not in (uid, 0):
        reason = "denied"
    elif not hasattr(os, "pidfd_open") or not hasattr(signal, "pidfd_send_signal"):
        reason = "unsupported"
    identity = []
    if not reason:
        try:
            status = read("/proc/"+pid+"/status")
            ids = re.search(r"^Uid:\s*(.+)$", status, re.M)
            groups = read("/proc/"+pid+"/cgroup")
            exe = os.stat("/proc/"+pid+"/exe")
            if (not ids or ids[1].split() != [str(uid)]*4 or not groups or ".service" in groups
                    or CRITICAL.search(groups) or "session-" not in groups and "user.slice" not in groups):
                reason = "protected"
            identity = [groups, exe.st_dev, exe.st_ino]
        except (OSError, Reject, ValueError):
            reason = "protected"
    binding = sha(boot, pid, ticks, uid, name, identity)
    cpu = (int(values[11])+int(values[12]))*100/max(1, uptime*hz-ticks)
    rss = max(0, int(values[21]))*os.sysconf("SC_PAGE_SIZE")
    return record(pid, clean(name, 64), values[0], binding, binding, [] if reason else ["term"], reason,
                  Owner=clean(user, 64), UID=str(uid), Started=int((epoch+ticks/hz)*1000),
                  CPU=round(cpu, 2), Memory=rss)


def processes(boot, target):
    hz = os.sysconf("SC_CLK_TCK")
    uptime = float(read("/proc/uptime").split()[0])
    with open("/proc/stat", "rt", encoding="ascii") as f:
        epoch = next(int(line.split()[1]) for line in f if line.startswith("btime "))
    chain = ancestors()
    rows = []
    pids = [target] if target else sorted((p for p in os.listdir("/proc") if PID.fullmatch(p)), key=int)
    for pid in pids[:2048]:
        try:
            rows.append(process(pid, boot, chain, hz, uptime, epoch))
        except (FileNotFoundError, ProcessLookupError, PermissionError, UnicodeError, IndexError, ValueError, Reject):
            if target:
                raise Reject("changed")
    rows.sort(key=lambda r: -r["CPU"])
    return rows[:MAX], len(rows) > MAX or len(pids) > 2048


def daemon():
    st = os.stat("/run/docker.sock", follow_symlinks=False)
    need(stat.S_ISSOCK(st.st_mode) and st.st_uid == 0 and not st.st_mode & 0o002, "protected")
    ident = run(DOCKER+["info", "--format", "{{.ID}}"], cap=256)
    need(re.fullmatch(r"[a-zA-Z0-9:-]{12,128}", ident), "unsupported")
    return sha(st.st_dev, st.st_ino, st.st_ctime_ns, ident)


# Only request these fields. No environment, labels, command, mount paths or log contents.
FORMAT = ("{{.Id}}|{{.Name}}|{{.State.Status}}|{{.State.StartedAt}}|{{.State.FinishedAt}}|"
          "{{with index .State \"Health\"}}{{.Status}}{{else}}"
          "{{with index .Config \"Healthcheck\"}}{{if eq (index .Test 0) \"NONE\"}}none{{else}}unknown{{end}}"
          "{{else}}none{{end}}{{end}}|"
          "{{.Config.Image}}|{{.HostConfig.Privileged}}|{{.HostConfig.NetworkMode}}|"
          "{{.HostConfig.PidMode}}|{{.HostConfig.IpcMode}}|{{if .HostConfig.CapAdd}}1{{else}}0{{end}}|"
          "{{range .Mounts}}{{.Type}} {{end}}|{{if .HostConfig.Devices}}1{{else}}0{{end}}|"
          "{{json .NetworkSettings.Ports}}|{{json .HostConfig.PortBindings}}|{{.HostConfig.PublishAllPorts}}")


def ssh_ports(local):
    # The login shell passes its SSH_CONNECTION as the first argument, because
    # sudo drops the variable. The profile's port can differ behind NAT.
    need(type(local) is int and 1 <= local <= 65535, "port")
    real = "".join(sys.argv[1:2]).split()[3:4]
    known = real and re.fullmatch(r"[1-9][0-9]{0,4}", real[0])
    return {local, int(real[0]) if known else 22}


def port_proof(raw, ssh_port):
    """Return (display, verified). Only a host port can take over the SSH listener."""
    protected = ssh_ports(ssh_port)
    shown = set()
    for text in raw[:2]:
        data = json.loads(text)
        if data is None:
            continue
        need(isinstance(data, dict), "port")
        for key, bindings in data.items():
            need(re.fullmatch(r"[0-9]{1,5}(?:-[0-9]{1,5})?/(?:tcp|udp|sctp)", key), "port")
            for item in bindings or []:
                host = item.get("HostPort") if isinstance(item, dict) else None
                need(isinstance(host, str), "port")
                if host in ("", "0"):
                    continue  # Docker picks a free port, which cannot be in use by SSH.
                span = re.fullmatch(r"([0-9]{1,5})(?:-([0-9]{1,5}))?", host)
                need(span, "port")
                first, last = int(span[1]), int(span[2] or span[1])
                need(1 <= first <= last <= 65535 and not any(first <= p <= last for p in protected), "port")
                if text is raw[1]:
                    shown.add(key + ":" + host)
    ports = ""
    items = sorted(shown)
    for i, item in enumerate(items):
        if len(ports) + len(item) > 180:
            ports += " +%d" % (len(items) - i)
            break
        ports += (" " if ports else "") + item
    return ports, ssh_port


# Stopping one of these can cut the person's own connection, or it has rights
# over the whole host. It is allowed, but approved separately every time.
LINK = re.compile(r"(?:^|[/_.-])(?:sshd?|dropbear|mosh|wg|frp|frpc|frps|tun|vpn|gost|derper|headscale)(?:$|[/_.:0-9-])|openssh|openvpn|wireguard|tailscale|zerotier|cloudflared|tunnel|v2ray|xray|sing-?box|shadowsocks|ngrok", re.I)


def caution(name, image, priv, net, pidmode, caps, devices):
    if priv != "false" or pidmode == "host" or caps != "0" or devices != "0":
        return "privileged"
    if net == "host" or net.startswith("container:"):
        return "hostnet"
    return "link" if LINK.search(name) or LINK.search(image) else ""


def container(line, server, ssh_port=0):
    fields = line.split("|")
    need(len(fields) in (15, 17))
    cid, name, state, start, end, health, image, priv, net, pidmode, ipc, caps, mounts, devices = fields[:14]
    # Docker lists the mounts in a different order each time.
    fields[12] = " ".join(sorted(mounts.split()))
    need(image and image == clean(image, 200))
    need(health in ("healthy", "unhealthy", "starting", "unknown", "none"))
    if health == "unknown" and state in ("created", "exited"):
        health = "pending"
    need(name.startswith("/"))
    name = name[1:]
    need(CID.fullmatch(cid) and NAME.fullmatch(name))
    reason = "protected" if health == "unknown" else ""
    try:
        need(len(fields) == 17, "port")
        ports, verified = port_proof(fields[14:], ssh_port)
    except (Reject, ValueError, RecursionError):
        ports, verified, reason = "", 0, "port"
    careful = caution(name, image, priv, net, pidmode, caps, devices)
    binding = sha(server, cid, name, image, verified, ports, careful)
    actions = [] if reason else {"running": ["stop", "restart"], "exited": ["start"], "created": ["start"]}.get(state, [])
    return record(cid, name, state, binding, sha(server, fields), actions, reason, Caution=careful,
                  Image=clean(image, 200), Ports=ports, VerifiedPort=verified, Health=clean(health), Generation=sha(start))


def containers(boot, target, ssh_port=0):
    server = sha(boot, daemon())
    ids = [target] if target else run(DOCKER+["container", "ls", "-aq", "--no-trunc"]).splitlines()
    need(all(CID.fullmatch(i) for i in ids))
    need(len(set(ids)) == len(ids))
    def fetch(batch):
        raw = run(DOCKER+["container", "inspect", "--format", FORMAT]+batch)
        return [container(line, server, ssh_port) for line in raw.splitlines()]
    rows, partial = inventory(ids, 64, fetch, target)
    if not target and any(r["State"] == "running" for r in rows):
        try:
            stats = run(DOCKER+["stats", "--no-stream", "--no-trunc", "--format", "{{.ID}}|{{.CPUPerc}}|{{.MemUsage}}"]
                        + [r["Target"] for r in rows if r["State"] == "running"][:64])
            lookup = {r["Target"]: r for r in rows}
            for line in stats.splitlines():
                key, cpu, mem = line.split("|")
                if key in lookup:
                    lookup[key]["Detail"] = clean(cpu+" · "+mem, 100)
        except (OSError, ValueError, Reject):
            pass
    return rows, partial


ADAPTER = {"services": (UNIT, services), "process": (PID, processes), "docker": (CID, containers)}


def logs(kind, target, minutes):
    need(minutes in (15, 60, 1440))
    if kind == "services":
        data = run(["/usr/bin/journalctl", "--no-pager", "--output=short-iso",
                    "--lines=80", "--since="+str(minutes)+" minutes ago", "--unit="+target], cap=65536, log=True)
        need(not data.startswith(("Hint:", "No journal files were opened", "Failed to")), "denied")
        return "" if data in ("-- No entries --", "No journal files were found.") else data
    need(kind == "docker")
    return run(DOCKER+["container", "logs", "--tail", "80", "--timestamps", "--since", str(minutes)+"m", target],
               cap=65536, log=True)


def outcome(before, after, action):
    if before["Binding"] != after["Binding"]:
        return "unverified"
    if action in ("enable", "disable"):
        return "verified" if after["Policy"] == action+"d" else "failed"
    if action == "stop":
        return "verified" if after["State"] in ("inactive", "exited") else "failed"
    if after["State"] not in ("active", "running") or after["Health"] not in ("success", "none", "healthy"):
        return "failed" if after["Health"] != "starting" else "unverified"
    if action == "reload" and after.get("Reload") != "success":
        return "unverified"
    if action in ("restart", "start") and after["Generation"] == before["Generation"]:
        return "unverified"
    return "verified"


def check_service(before, action, initial, query, boot, target):
    # Observe the same instance twice. This is a bounded startup check,
    # never a second submission or a guarantee of future business health.
    if initial["Binding"] != before["Binding"]:
        return "unverified", initial
    if initial["State"] == "failed":
        return "failed", initial
    time.sleep(1.25)
    rows, _ = query(boot, target)
    need(len(rows) == 1)
    final = rows[0]
    if final["Binding"] != before["Binding"]:
        return "unverified", final
    if final["State"] in ("failed", "inactive"):
        return "failed", final
    if (initial["Generation"] != final["Generation"] or
            before["State"] == "active" and before["Generation"] == "0"*64 or
            initial["Generation"] == "0"*64 or
            action == "reload" and initial["Generation"] != before["Generation"] or
            initial["State"] != "active" or final["State"] != "active" or
            outcome(before, initial, action) != "verified"):
        return "unverified", final
    return outcome(before, final, action), final


def execute(q):
    global started, checked
    need(sys.platform == "linux" and sys.version_info >= (3, 8), "unsupported")
    account = pwd.getpwuid(os.geteuid())
    need(account.pw_name == q["User"] and str(os.geteuid()) == q["UID"]
         and (os.geteuid() == 0) == (q["User"] == "root"), "identity")
    boot = timespec()
    kind, target, mode, action = q["Kind"], q["Target"], q["Mode"], q["Action"]
    need(kind in ADAPTER and mode in ("list", "probe", "logs", "commit"))
    pattern, query = ADAPTER[kind]
    if kind == "docker":
        query = lambda boot, target: containers(boot, target, q.get("SSHPort"))
    if mode == "list":
        need(not target and not action)
        rows, truncated = query(boot, "")
        return dict(Rows=rows, Truncated=truncated)
    need(pattern.fullmatch(target) and (kind != "process" or 1 < int(target) <= 4194304))
    handle = None
    if kind == "process" and mode == "commit":
        need(hasattr(os, "pidfd_open") and hasattr(signal, "pidfd_send_signal"), "unsupported")
        handle = os.pidfd_open(int(target))
    if kind == "services" and action in ("enable", "disable"):
        rows, _ = query(boot, target, True)
    else:
        rows, _ = query(boot, target)
    need(len(rows) == 1)
    row = rows[0]
    need(row["Target"] == target and row["Binding"] == q["Binding"] and row["Version"] == q["Version"])
    if mode == "logs":
        return dict(Log=logs(kind, target, q["Minutes"]))
    need(action in row["Actions"] or mode == "probe" and kind != "process" and action == "allow" and row["Actions"],
         row["Reason"] or "changed")
    if mode == "probe":
        if kind == "process":
            fd = os.pidfd_open(int(target))
            os.close(fd)
        return dict(Rows=[row])
    if handle is not None:
        poller = select.poll()
        poller.register(handle, select.POLLIN)
        need(not poller.poll(0))
        started = True
        signal.pidfd_send_signal(handle, signal.SIGTERM)
        checked = True
        return dict(Result="verified" if poller.poll(2500) else "unverified")
    if kind == "docker":
        fresh, _ = query(boot, target)
        need(len(fresh) == 1 and fresh[0]["Version"] == row["Version"] and
             fresh[0]["Binding"] == row["Binding"] and action in fresh[0]["Actions"])
    args = CTL+[action, "--", target] if kind == "services" else DOCKER+["container", action, target]
    started = True
    run(args, timeout=30, cap=65536)
    checked = True
    rows, _ = query(boot, target)
    need(len(rows) == 1)
    after = rows[0]
    if kind == "services" and action in ("start", "restart", "reload"):
        result, final = check_service(row, action, after, query, boot, target)
        return dict(Result=result, Initial=after, Rows=[final])
    return dict(Result=outcome(row, after, action), Rows=[after])


def main(handle):
    try:
        reply = handle(json.loads(sys.stdin.buffer.readline(4096)))
    except Exception as exc:
        reason = (str(exc) if isinstance(exc, Reject) else "missing" if isinstance(exc, FileNotFoundError)
                  else "denied" if isinstance(exc, PermissionError) else "unsupported")
        reply = dict(Error=reason, Result="unverified" if checked else "unknown" if started else "")
    print(json.dumps(reply, separators=(",", ":")))


if __name__ == "__main__":
    main(execute)
