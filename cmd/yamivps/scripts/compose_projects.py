"""Existing Compose projects. Appended to managed_ops.py and uses its container rules.

Projects are found by the labels that Compose leaves on its containers. Volumes
are never removed, and an update that fails its checks leaves every container alone.
"""
PLUGIN = ["/usr/bin/docker", "--host", "unix:///run/docker.sock", "--config"]
KEY = "com.docker.compose."
PROJECT = re.compile(r"[a-z0-9][a-z0-9_-]{0,100}")
WANTED = ("project", "service", "project.working_dir", "project.config_files", "project.environment_file", "oneoff", "config-hash")
DETAIL = FORMAT + "\x1f{{.State.ExitCode}}\x1f{{.Image}}\x1f{{json .Mounts}}\x1f" + "\x1f".join(
    '{{with index .Config.Labels "%s"}}{{json .}}{{else}}""{{end}}' % (KEY + name) for name in WANTED)
DOES = {"composeStart": "start", "composeStop": "stop", "composeRestart": "restart"}
FILE_LIMIT = 1 << 20
changed = False  # containers may have been touched


class Failed(Exception):
    """Compose itself refused. Its own words explain why."""
    def __init__(self, code, message):
        super().__init__(code)
        self.message = message


def words(raw, lines=4):
    text = re.sub(r"\x1b\[[0-9;]*[A-Za-z]", "", raw.decode("utf-8", "replace"))
    text = " / ".join([line.strip() for line in text.splitlines() if line.strip()][-lines:])
    return clean(text, 500)


# ---- What exists ----

def inspect(server, port):
    ids = run(DOCKER + ["container", "ls", "-aq", "--no-trunc", "--filter", "label=" + KEY + "project"]).splitlines()
    need(len(ids) <= MAX and all(CID.fullmatch(i) for i in ids), "limit")
    found = []
    for i in range(0, len(ids), 64):
        for line in run(DOCKER + ["container", "inspect", "--format", DETAIL] + ids[i:i+64]).splitlines():
            parts = line.split("\x1f")
            need(len(parts) == 4 + len(WANTED))
            row = container(parts[0], server, port)
            row.update(Exit=int(parts[1]), ImageID=parts[2], Mounts=json.loads(parts[3]) or [],
                       Labels=dict(zip(WANTED, map(json.loads, parts[4:]))))
            if row["Labels"]["oneoff"] != "True" and PROJECT.fullmatch(row["Labels"]["project"]):
                found.append(row)
    return found


def existing_file(path):
    """The real path, so that the editor never has to follow a link."""
    if not path.startswith("/") or path != clean(path, 1024):
        return ""
    real = os.path.realpath(path)
    return real if os.path.isfile(real) else ""


def describe(name, rows):
    """One project. Update says why it cannot be updated here, or is empty."""
    first = rows[0]["Labels"]
    folder, listed, env = (first["project." + k] for k in ("working_dir", "config_files", "environment_file"))
    listed, env = [f for f in listed.split(",") if f], [f for f in env.split(",") if f]
    files = [existing_file(f) for f in listed]
    update = ""
    if any(r["Labels"][k] != first[k] for r in rows for k in ("project.working_dir", "project.config_files")):
        update = "composeMixed"
    elif not folder.startswith("/") or not os.path.isdir(folder) or not files or not all(files):
        update = "composeFiles"
    elif any(r["Reason"] == "port" and r["State"] == "running" for r in rows):
        update = "composePort"
    extra = [existing_file(f) for f in env or [folder + "/.env"]]
    if env and not all(extra):
        update = update or "composeFiles"
    states = {r["State"] for r in rows}
    held = any(r["Reason"] for r in rows)
    actions = [] if held else [a for a, on in (("composeStart", states & {"exited", "created"}),
                                               ("composeStop", "running" in states), ("composeRestart", "running" in states)) if on]
    return dict(Name=name, Folder=clean(folder, 1024), Update=update, Actions=actions,
                Reason=next((r["Reason"] for r in rows if r["Reason"]), ""),
                Caution=next((r["Caution"] for r in rows if r["Caution"]), ""),
                Files=[f for f in files if f], Env=[f for f in extra if f],
                Containers=[dict(Name=r["Name"], Service=clean(r["Labels"]["service"], 100), State=r["State"], Health=r["Health"],
                                 Image=r["Image"], Ports=r["Ports"], Caution=r["Caution"], Reason=r["Reason"]) for r in rows]), listed, env


def projects(server, port, only=""):
    groups = {}
    for row in inspect(server, port):
        groups.setdefault(row["Labels"]["project"], []).append(row)
    need(not only or only in groups, "missing")
    return {n: sorted(g, key=lambda r: r["Name"]) for n, g in sorted(groups.items()) if n == (only or n)}


# ---- Compose itself ----

def compose(name, folder, files, env, args, timeout, stdin=None, cap=4 << 20):
    """Run the installed Compose with the files that the project was started with."""
    owner = os.stat(folder)
    try:
        person = pwd.getpwuid(owner.st_uid)
        home, user = person.pw_dir, person.pw_name
    except KeyError:
        home, user = "/root", "root"
    # ${HOME} and ~ in the file mean the project owner's folder, also through
    # sudo. Registry logins and plugins still come from the account that runs this.
    settings = dict(PATH="/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", LC_ALL="C.UTF-8", HOME=home, USER=user, PWD=folder)
    command = PLUGIN + [pwd.getpwuid(os.geteuid()).pw_dir + "/.docker", "compose", "--ansi", "never", "--project-name", name,
                        "--project-directory", folder]
    for f in files:
        command += ["--file", f]
    for f in env:
        command += ["--env-file", f]
    # Its own session: a dropped connection must not stop it halfway.
    with subprocess.Popen(command + args, stdin=subprocess.PIPE if stdin is not None else subprocess.DEVNULL, stdout=subprocess.PIPE,
                          stderr=subprocess.PIPE, cwd=folder, env=settings, start_new_session=True) as child:
        try:
            out, err = child.communicate(stdin, timeout=timeout)
        except subprocess.TimeoutExpired:
            os.killpg(child.pid, signal.SIGTERM)
            try:
                child.communicate(timeout=10)
            except subprocess.TimeoutExpired:
                os.killpg(child.pid, signal.SIGKILL)
            raise Reject("timeout")
    need(len(out) <= cap, "limit")
    return child.returncode, out, err


def check(q, view, listed, env, body):
    """Test an edited file before it is saved. Nothing is written."""
    path = q["Path"]
    need(0 < len(body) <= FILE_LIMIT and path in view["Files"] + view["Env"], "composeFiles")
    if path in view["Files"]:
        files, extra = ["-" if existing_file(f) == path else f for f in listed], env
    else:
        # Compose reads this file more than once. It exists in memory only.
        memory = os.memfd_create("env")
        os.write(memory, body)
        name = "/proc/%d/fd/%d" % (os.getpid(), memory)
        files, extra = listed, [name if existing_file(f) == path else f for f in env or [path]]
    code, _, err = compose(view["Name"], view["Folder"], files, extra, ["config", "--quiet"], 20, body)
    if code:
        raise Failed("composeSyntax", words(err))
    return dict(Warnings=unset(err))


def unset(err):
    names = re.findall(r'\\?"([A-Za-z_][A-Za-z0-9_]{0,63})\\?" variable is not set', err.decode("utf-8", "replace"))
    return sorted(set(names))[:20]


def source_of(mount, volumes):
    if mount.get("type") == "bind":
        return os.path.normpath(mount.get("source", ""))
    if mount.get("type") == "volume" and mount.get("source"):
        return "volume " + (volumes.get(mount["source"]) or {}).get("name", mount["source"])
    return ""  # anonymous volumes are carried over by Compose


def moves(rows, service, volumes):
    """Folders of a running service that would get another source and so look empty."""
    now = {m["target"].rstrip("/"): source_of(m, volumes) for m in service.get("volumes") or []}
    result = []
    for m in rows[0]["Mounts"]:
        target = m.get("Destination", "").rstrip("/")
        old = m.get("Source", "") if m.get("Type") == "bind" else "volume " + m.get("Name", "") if m.get("Type") == "volume" else ""
        if not old or now.get(target) == old or re.fullmatch("volume [0-9a-f]{64}", old) and not now.get(target):
            continue
        if m["Type"] == "bind" and now.get(target) and os.path.realpath(now[target]) == os.path.realpath(old):
            continue
        result.append([clean(target, 200), clean(old, 200), clean(now.get(target, ""), 200)])
    return sorted(result)  # Docker lists them in a different order each time


def plan(view, listed, env, rows, server, port):
    need(not view["Update"], view["Update"])
    base = view["Name"], view["Folder"], listed, env
    code, out, err = compose(*base, ["config", "--format", "json"], 20)
    if code:
        raise Failed("composeSyntax", words(err))
    model = json.loads(out)
    code, hashes, _ = compose(*base, ["config", "--hash", "*"], 20)
    need(code == 0, "unsupported")
    hashes = dict(line.split()[:2] for line in hashes.decode().splitlines() if len(line.split()) == 2)
    current = {}
    for row in rows:
        current.setdefault(row["Labels"]["service"], []).append(row)
    guarded = ssh_ports(port)
    steps, mounts = [], []
    for name, service in sorted(model["services"].items()):
        for item in service.get("ports") or []:
            first, _, last = str(item.get("published") or "0").partition("-")
            need(not any(int(first) <= p <= int(last or first) for p in guarded), "composePort")
        have = current.get(name)
        steps.append(dict(Service=clean(name, 100), Image=clean(service.get("image") or "", 200), Build="build" in service,
                          Before=have[0]["Image"] if have else "",
                          Change="new" if not have else "config" if have[0]["Labels"]["config-hash"] != hashes.get(name) else ""))
        if have:
            mounts += [[clean(name, 100)] + m for m in moves(have, service, model.get("volumes") or {})]
    need(0 < len(steps) <= 100 and len(mounts) <= 200, "limit")
    stamp = sha(server, [r["Version"] for r in rows], view["Files"], view["Env"])
    # The digest covers every value after substitution, also from included files.
    return dict(Steps=steps, Mounts=mounts, Left=sorted(clean(s, 100) for s in current.keys() - model["services"].keys()),
                Warnings=unset(err), Parent=stamp, Hash=hashlib.sha256(out).hexdigest(), Size=len(out),
                Version=sha(stamp, hashlib.sha256(out).hexdigest())), base


def troubled(name, server, port):
    """Containers that are not as they should be after a start or an update."""
    bad = []
    for row in projects(server, port, name)[name]:
        if row["State"] == "restarting" or row["Health"] == "unhealthy" or row["State"] == "exited" and row["Exit"]:
            bad.append("%s: %s%s" % (row["Name"], row["Health"] if row["Health"] == "unhealthy" else row["State"],
                                     " (%d)" % row["Exit"] if row["Exit"] else ""))
    return bad


def update(q, reply, base, server):
    global changed
    if q.get("Pull"):
        code, _, err = compose(*base, ["pull", "--quiet", "--ignore-buildable"], 1500)
        if code:
            raise Failed("composePull", words(err))
    changed = True
    # No --build, no --remove-orphans and no answer to a question about volumes.
    code, _, err = compose(*base, ["up", "--detach", "--no-build", "--quiet-pull"], 600)
    if code:
        raise Failed("composeUp", words(err))
    return settle(q, reply, server)


def settle(q, reply, server, states=()):
    # Long enough to catch a container that fails as soon as it starts.
    time.sleep(3)
    bad = troubled(q["Project"], server, q["ServerPort"]) if not states else [
        r["Name"] + ": " + r["State"] for r in projects(server, q["ServerPort"], q["Project"])[q["Project"]] if r["State"] not in states]
    if bad:
        raise Failed("composeState", clean(", ".join(bad), 500))
    return reply


def act(q, view, rows, server):
    global changed
    need(q["Op"] in view["Actions"], view["Reason"] or "changed")
    stamp = sha(server, [r["Version"] for r in rows])
    empty = hashlib.sha256(b"").hexdigest()
    reply = dict(Parent=stamp, Version=stamp, Hash=empty, Size=0)
    if not q["Commit"]:
        return dict(reply, Caution=view["Caution"])
    need(q["Parent"] == stamp, "changed")
    changed = True
    # Works from labels alone, in the order of the project's dependencies.
    code, _, err = compose(q["Project"], "/", [], [], [DOES[q["Op"]]], 180)
    if code:
        raise Failed("composeUp", words(err))
    return settle(q, reply, server, ("exited", "created") if q["Op"] == "composeStop" else ())


def handle(q, body):
    account = pwd.getpwuid(os.geteuid())
    need(sys.platform == "linux" and sys.version_info >= (3, 8), "unsupported")
    need(account.pw_name == q["User"] and str(os.geteuid()) == q["UID"] and (os.geteuid() == 0) == (q["User"] == "root"), "identity")
    op, port = q["Op"], q["ServerPort"]
    need(op in ("composeList", "composeCheck", "composeUpdate") or op in DOES)
    need(not q["Commit"] or op == "composeUpdate" or op in DOES)
    server = sha(timespec(), daemon())
    if op == "composeList":
        return dict(Projects=[describe(n, rows)[0] for n, rows in projects(server, port).items()])
    need(PROJECT.fullmatch(q["Project"]))
    rows = projects(server, port, q["Project"])[q["Project"]]
    view, listed, env = describe(q["Project"], rows)
    if op == "composeCheck":
        return check(q, view, listed, env, body)
    if op in DOES:
        return act(q, view, rows, server)
    found, base = plan(view, listed, env, rows, server, port)
    if not q["Commit"]:
        return found
    need(all(found[k] == q[k] for k in ("Parent", "Hash", "Size", "Version")), "changed")
    return update(q, {k: found[k] for k in ("Parent", "Hash", "Size", "Version")}, base, server)


def compose_main():
    signal.signal(signal.SIGHUP, signal.SIG_IGN)
    q = {}
    try:
        q = json.loads(sys.stdin.buffer.readline(16384))
        reply = handle(q, sys.stdin.buffer.read(FILE_LIMIT + 1))
    except Failed as exc:
        reply = dict(Error=str(exc), Message=exc.message, Partial=False, NotCommitted=not changed)
    except Exception as exc:
        reason = (str(exc) if isinstance(exc, Reject) else "missing" if isinstance(exc, FileNotFoundError)
                  else "denied" if isinstance(exc, PermissionError) else "unsupported")
        reply = dict(Error="unknown") if changed else dict(Error=reason, Partial=False, NotCommitted=True)
    if q.get("Commit") is True:
        reply["Attempt"] = q.get("Attempt")
    print(json.dumps(reply, separators=(",", ":")))


if __name__ == "__main__":
    compose_main()
