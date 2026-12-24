"""Nginx sites. Appended to host_files.py, whose rules, writes and backups it uses.

Every change is written, tested with the server's own `nginx -T`, and put back
when that test fails. The running Nginx keeps its old configuration until a
separate reload.
"""
import signal
import subprocess

NGINX = "/usr/sbin/nginx"
PID_FILE = "/run/nginx.pid"
CONF, AVAILABLE, ENABLED = ("/etc/nginx/" + d for d in ("conf.d", "sites-available", "sites-enabled"))
OFF = ".disabled"
MAX_SITES = 512
EDITS = {"siteEdit": "replace", "siteUndo": "rollback", "siteNew": "upload"}
EMPTY = sha(b"")


def probe():
    """Test the whole configuration. Returns the errors and the files that Nginx reads."""
    try:
        done = subprocess.run([NGINX, "-T"], stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                              cwd="/", env=dict(PATH="/usr/sbin:/usr/bin:/sbin:/bin", LC_ALL="C"), timeout=20)
    except FileNotFoundError:
        raise Refused("siteMissing")
    except subprocess.TimeoutExpired:
        return "nginx -t: timeout", set()
    if done.returncode == 0:
        loaded = re.findall(rb"^# configuration file (/.+):$", done.stdout, re.M)
        return "", {os.fsdecode(name) for name in loaded}
    lines = [line for line in done.stderr.decode("utf-8", "replace").splitlines()
             if re.search(r"\[(?:emerg|alert|crit|error)\]", line)] or ["nginx -t: exit %d" % done.returncode]
    text = " / ".join(line.split("nginx: ", 1)[-1] for line in lines[-3:])
    return "".join(c if c.isprintable() else " " for c in text)[:400], set()


def names(folder):
    try:
        found = sorted(n for n in os.listdir(folder) if legal(n) and n[0] != "." and n[-1] != "~")
    except (FileNotFoundError, NotADirectoryError):
        return []
    require(len(found) <= MAX_SITES, "siteFull")
    return found


def sites(loaded=()):
    """One row for each real file. Path is what gets edited, Link is how Nginx finds it."""
    rows, links = {}, []

    def add(path, on, link="", fixed=False):
        row = rows.setdefault(path, dict(Path=path, Link="", Enabled=False, Loaded=False, Fixed=fixed))
        row.update(Enabled=row["Enabled"] or on, Link=row["Link"] or link, Fixed=row["Fixed"] or fixed,
                   Loaded=row["Loaded"] or path in loaded or link in loaded)

    for folder in (CONF, AVAILABLE, ENABLED):
        for name in names(folder):
            path = folder + "/" + name
            if folder == CONF and not name.endswith((".conf", ".conf" + OFF)):
                continue
            if os.path.islink(path):
                links.append(path)
            elif os.path.isfile(path):
                add(path, folder == ENABLED or folder == CONF and not name.endswith(OFF), fixed=folder == ENABLED)
    for link in links:
        real = os.path.realpath(link)
        if os.path.isfile(real) and all(legal(p) for p in real[1:].split("/")):
            # Only a link that this program can put back may be switched off.
            simple = os.path.dirname(link) == ENABLED and os.path.dirname(real) == AVAILABLE
            many = simple and rows.get(real, {}).get("Link")
            add(real, os.path.dirname(link) != AVAILABLE, link, not simple or bool(many))
    return rows


def site(path):
    row = sites().get(path)
    require(row is not None, "siteUnknown")
    return row


def place_of(path):
    fd, signature = enter(os.path.dirname(path))
    return fd, signature, os.path.basename(path)


def state_of(row):
    """Changes when the file, its link or its status does."""
    fd, _, name = place_of(row["Path"])
    st = look(fd, name)
    os.close(fd)
    require(st is not None, "changed")
    return sha(repr((row["Path"], row["Link"], row["Enabled"], version(st, ""))).encode())


def blames(broken, message, *paths):
    """Whether this change has to be undone. Nginx reports one error at a time, so
    a configuration that was broken before can be repaired file by file."""
    return bool(message) and (not broken or any(re.search(re.escape(p) + r":\d", message) for p in paths if p))


def stopped(code, message):
    return dict(Error=code, Message=message, Partial=False, NotCommitted=False)


# ---- Content ----

def put_back(path, original, installed, digest, nonce):
    """Undo exactly our own write. Anything newer than it is left alone."""
    place, _, name = place_of(path)
    folder = os.open(".", DIR, dir_fd=place)
    now = look(folder, name)
    require(now is not None and version(now, digest) == installed, "changed")
    if original is None:
        os.unlink(name, dir_fd=folder)
        os.fsync(folder)
        return
    fd, st, before = original
    temp = ".yv-part-" + nonce
    part = os.open(temp, NEW, 0o600, dir_fd=folder)
    try:
        os.lseek(fd, 0, os.SEEK_SET)
        write_all(part, os.read(fd, st.st_size))
        dress_like(part, fd, st)
        os.fsync(part)
        require(scan(part, os.fstat(part)) == before, "sync")
        os.replace(temp, name, src_dir_fd=folder, dst_dir_fd=folder)
    except BaseException:
        os.unlink(temp, dir_fd=folder)
        raise
    finally:
        os.close(part)
    os.fsync(folder)
    # The backup made a moment ago now equals the file itself.
    box = store(path)
    for item in copies(path):
        if item["Slot"].endswith("-" + nonce):
            os.unlink(item["Slot"], dir_fd=box)


def edit(q, stream):
    path, new = q["Path"], q["Op"] == "siteNew"
    folder, name = os.path.split(path)
    if new:
        require(folder == (AVAILABLE if os.path.isdir(AVAILABLE) else CONF) and name[0] != "."
                and (folder == AVAILABLE or name.endswith(".conf")), "path")
    else:
        link = site(path)["Link"]
    inner = dict(q, Op=EDITS[q["Op"]])
    if not q["Commit"]:
        view = run(inner, stream)
        require(not new or "Version" not in view, "exists")
        return view
    original = None
    if not new:
        fd, st = open_file(place_of(path)[0], name, TEXT, True)
        original = fd, st, scan(fd, st)
        require(version(st, original[2]) == q["Version"], "changed")
    broken, _ = probe()
    done = run(inner, stream)
    message, _ = probe()
    if not blames(broken, message, path, "" if new else link):
        return done
    put_back(path, original, done["Version"], q["Hash"], q["ID"])
    return stopped("siteBroken" if broken else "siteTest", message)


# ---- Enable, disable, reload ----

def shift(folder, a, b):
    """Rename without ever replacing another file."""
    os.link(a, b, src_dir_fd=folder, dst_dir_fd=folder, follow_symlinks=False)
    os.unlink(a, dir_fd=folder)


def switch(q):
    global sent
    on, path = q["Op"] == "siteEnable", q["Path"]
    row = site(path)
    require(not row["Fixed"], "siteFixed")
    require(row["Enabled"] != on, "same")
    folder, name = os.path.split(path)
    linked = folder == AVAILABLE
    place, signature = enter(ENABLED if linked else folder)
    state = state_of(row)
    result = dict(Parent=signature, Version=state, Hash=EMPTY, Size=0)
    if not q["Commit"]:
        return result
    require(q["Parent"] == signature and q["Version"] == state, "changed")
    place = for_writing(place)
    if linked:
        link = os.path.basename(row["Link"]) or name
        target = path if on else os.readlink(link, dir_fd=place)
        def do(enable):
            if enable:
                os.symlink(target, link, dir_fd=place)
            else:
                require(os.readlink(link, dir_fd=place) == target, "changed")
                os.unlink(link, dir_fd=place)
        seen = ENABLED + "/" + link
    else:
        require(on == name.endswith(OFF), "siteFixed")
        other = name[:-len(OFF)] if on else name + OFF
        def do(enable):
            shift(place, *((name, other) if enable == on else (other, name)))
        seen = folder + "/" + other
    broken, _ = probe()
    do(on)
    sent = True
    os.fsync(place)
    message, loaded = probe()
    if blames(broken, message, path, seen) or on and not message and seen not in loaded:
        do(not on)
        os.fsync(place)
        return stopped("siteBroken" if broken else "siteTest" if message else "siteInclude", message)
    return result


def processes():
    found = {}
    for pid in os.listdir("/proc"):
        if pid.isdigit():
            try:
                with open("/proc/" + pid + "/stat", "rb") as f:
                    head, _, rest = f.read().rpartition(b")")
            except OSError:
                continue
            rest = rest.split()
            found[int(pid)] = (head.partition(b"(")[2], int(rest[1]), rest[19])
    return found


def master():
    try:
        with open(PID_FILE, encoding="ascii") as f:
            pid = int(f.read(16))
    except (OSError, ValueError):
        return 0
    return pid if processes().get(pid, ("",))[0] == b"nginx" else 0


def reload(q):
    global sent
    pid = master()
    require(pid, "siteStopped")
    result = dict(Parent=EMPTY, Version=EMPTY, Hash=EMPTY, Size=0)
    if not q["Commit"]:
        return result
    message, _ = probe()
    if message:
        return dict(stopped("siteTest", message), NotCommitted=True)
    workers = lambda: {(p, v[2]) for p, v in processes().items() if v[1] == pid}
    before = workers()
    sent = True
    os.kill(pid, signal.SIGHUP)
    # A master that cannot apply the configuration, for example because a port
    # is taken, keeps its old workers and says so only in its own log.
    end = time.monotonic() + 8
    while time.monotonic() < end:
        if workers() - before:
            return result
        time.sleep(0.1)
    return stopped("siteStale", "")


def sites_main(q, stream):
    # A dropped connection must not stop between a write and its test.
    signal.signal(signal.SIGHUP, signal.SIG_IGN)
    require(root() and q["User"] == "root" and q["UID"] == "0", "path")
    op = q["Op"]
    require(op in EDITS or op in ("siteList", "siteRead", "siteEnable", "siteDisable", "siteReload"), "path")
    require(not q["Commit"] or op not in ("siteList", "siteRead"), "path")
    if op == "siteList":
        message, loaded = probe()
        return dict(Sites=sorted(sites(loaded).values(), key=lambda r: r["Path"]), Broken=message, Running=bool(master()),
                    Real=AVAILABLE if os.path.isdir(AVAILABLE) else CONF)
    if op == "siteReload":
        return reload(q)
    checked_path(q["Path"])
    if op == "siteRead":
        site(q["Path"])
        view = run(dict(q, Op="preview"), stream)
        return dict(view, Copies=copies(q["Path"]))
    if op in EDITS:
        return edit(q, stream)
    return switch(q)


if __name__ == "__main__":
    main(sites_main)
