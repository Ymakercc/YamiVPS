"""Fixed, one-shot sudo helper. Only a small, closed Nginx site grammar is accepted."""
import ctypes
import errno
import fcntl
import hashlib
import json
import os
import re
import stat
import sys

ROOT = "/etc/nginx/conf.d"
STORE = ".yv-nginx"
DIR = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
SITE = re.compile(r"[a-z0-9][a-z0-9_.-]{0,58}\.conf")
NONCE = re.compile("[a-f0-9]{32}")
HASH = re.compile("[a-f0-9]{64}")
FIELDS = ("client_max_body_size", "keepalive_timeout", "client_body_timeout")
MAX = (1024, 300, 300)
MODES = (0o600, 0o640, 0o644)
LIMIT = 8192
OWNER = 0
outcome = "before"


class Stop(Exception):
    pass


def check(test, code="siteUnsafe"):
    if not test:
        raise Stop(code)


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def stamp(st):
    return (st.st_dev, st.st_ino, st.st_mode, st.st_uid, st.st_gid)


def signature(st, data):
    return (stamp(st), st.st_mtime_ns, st.st_size, digest(data))


def version(st, data):
    return digest(repr((signature(st, data), st.st_ctime_ns)).encode())


def mount(fd):
    with open("/proc/self/fdinfo/%d" % fd, encoding="ascii") as src:
        for line in src:
            if line.startswith("mnt_id:"):
                return int(line.split()[1])
    raise Stop("unsupported")


def site_name(name):
    return isinstance(name, str) and SITE.fullmatch(name) and ".." not in name and not any(
        x in name for x in ("secret", "password", "token", "private", "credential", "id_rsa", "id_ed25519"))


def parse(data):
    # No general Nginx interpreter, includes, quoted text, escapes or variables.
    # All non-editable lines must fully match the accepted static-site grammar.
    check(0 < len(data) <= LIMIT and data.endswith(b"\n")
          and re.fullmatch(rb"[\t\n -~]+", data), "siteSyntax")
    rows = data.decode("ascii").splitlines(keepends=True)
    check(len(rows) <= 128, "siteSyntax")
    lines = [(i, row.strip()) for i, row in enumerate(rows) if row.strip()]
    check(len(lines) >= 5 and re.fullmatch(r"server[ \t]*\{", lines[0][1])
          and lines[-1][1] == "}", "siteSyntax")
    seen, nums, indexes = set(), [0]*3, [-1]*3
    fixed = {"listen": r"(?:80|8080)", "index": r"index\.html?",
             "server_name": r"(?:_|[a-z0-9][a-z0-9.-]{0,120})",
             "root": r"/var/www/[a-zA-Z0-9_-]{1,64}(?:/[a-zA-Z0-9_-]{1,64}){0,3}"}
    for i, line in lines[1:-1]:
        match = re.fullmatch(r"([a-z_]+)[ \t]+([^ \t;]+)[ \t]*;", line)
        check(match, "siteSyntax")
        key, value = match.groups()
        check(key not in seen, "siteSyntax")
        seen.add(key)
        if key in fixed:
            check(re.fullmatch(fixed[key], value), "siteSyntax")
            continue
        check(key in FIELDS, "siteSyntax")
        k = FIELDS.index(key)
        num = re.fullmatch(r"([1-9][0-9]{0,3})" + ("[mM]" if not k else "s?"), value)
        check(num and int(num[1]) <= MAX[k], "siteSyntax")
        nums[k], indexes[k] = int(num[1]), i
    check({"listen", "server_name", "root"} <= seen, "siteSyntax")
    return rows, nums, indexes, lines[-1][0]


def render(data, values):
    rows, old, indices, end = parse(data)
    check(type(values) is list and len(values) == 3 and
          all(type(x) is int and 0 <= x <= MAX[i] for i, x in enumerate(values)), "siteSyntax")
    for i, value in enumerate(values):
        if value == old[i]:
            continue
        line = "    %s %d%s;\n" % (FIELDS[i], value, "s" if i else "m") if value else ""
        if indices[i] >= 0:
            rows[indices[i]] = line
        else:
            rows.insert(end, line)
            end += 1
    candidate = "".join(rows).encode("ascii")
    check(parse(candidate)[1] == values, "siteSyntax")
    return candidate


def structure(data):
    rows, _, positions, _ = parse(data)
    return [v for i, v in enumerate(rows) if i not in positions]


def lock(fd):
    fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)


def directory(parent, name, private=False):
    fd = os.open(name, DIR, dir_fd=parent)
    st = os.fstat(fd)
    check(st.st_uid == st.st_gid == OWNER and not st.st_mode & 0o7022
          and (not private or stat.S_IMODE(st.st_mode) == 0o700)
          and not os.listxattr(fd) and mount(fd) == mount(parent))
    return fd


def tree():
    root = os.open("/", DIR)
    ids = []
    for component in ROOT[1:].split("/"):
        child = directory(root, component)
        ids.append((stamp(os.fstat(child)), mount(child)))
        os.close(root)
        root = child
    return root, digest(repr(ids).encode())


def read_file(folder, name, private=False, take_lock=False):
    pin = os.open(name, os.O_PATH | os.O_NOFOLLOW, dir_fd=folder)
    try:
        st = os.fstat(pin)
        check(stat.S_ISREG(st.st_mode) and st.st_uid == st.st_gid == OWNER
              and st.st_nlink == 1 and stat.S_IMODE(st.st_mode) in ((0o600,) if private else MODES)
              and 0 < st.st_size <= LIMIT and mount(pin) == mount(folder))
        fd = os.open("/proc/self/fd/%d" % pin, os.O_RDONLY)
    finally:
        os.close(pin)
    try:
        if take_lock:
            lock(fd)
        check(not os.listxattr(fd))
        with os.fdopen(os.dup(fd), "rb") as file:
            data = file.read(LIMIT+1)
        check(len(data) == st.st_size, "changed")
        for now in (os.fstat(fd), os.stat(name, dir_fd=folder, follow_symlinks=False)):
            check(now.st_nlink == 1 and version(now, data) == version(st, data), "changed")
        if take_lock:
            fd = None  # retain the lock until this one-shot helper exits
        return st, data
    finally:
        if fd is not None:
            os.close(fd)


def write_new(folder, name, data, mode=0o600):
    fd = os.open(name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, mode, dir_fd=folder)
    try:
        os.fchmod(fd, mode)
        view = memoryview(data)
        while view:
            n = os.write(fd, view)
            check(n > 0, "sync")
            view = view[n:]
        os.fsync(fd)
    finally:
        os.close(fd)
    st, got = read_file(folder, name, mode == 0o600, name == "stage")
    check(got == data and stat.S_IMODE(st.st_mode) == mode, "sync")
    os.fsync(folder)
    return st


def slots(store):
    items = []
    with os.scandir(store) as scan:
        for item in scan:
            check(len(items) < 128 and NONCE.fullmatch(item.name), "siteFull")
            items.append(item.name)
    return items


def proof(journal, after):
    return digest(journal + after.encode()).encode()


def target_key(q, sig, slot, right):
    # All sudo identities must see an unresolved exchange on this target.
    return digest(repr((sig, q["Path"], slot, right)).encode()).encode()


def prepared(q, sig, slot, left, right):
    owner = digest(repr((q["Binding"], sig, q["Path"], slot, left, right)).encode()).encode()
    return target_key(q, sig, slot, right) + owner


def status(store, slot, q, sig, st, old):
    child = directory(store, slot, True)
    try:
        try:
            _, journal = read_file(child, "prepared", True)
        except FileNotFoundError:
            return None
        if not journal.startswith(target_key(q, sig, slot, signature(st, old))):
            return None
        try:
            _, receipt = read_file(child, "verified", True)
        except (FileNotFoundError, Stop):
            return True
        return receipt != proof(journal, version(st, old))
    finally:
        os.close(child)


def previous(store, slot, q, sig, current_st, data):
    check(NONCE.fullmatch(slot) and store is not None, "changed")
    child = directory(store, slot, True)
    try:
        _, backup = read_file(child, "before", True)
        other, displaced = read_file(child, "stage")
        _, journal = read_file(child, "prepared", True)
        check(displaced == backup and structure(backup) == structure(data)
              and journal == prepared(q, sig, slot, signature(other, displaced),
                                      signature(current_st, data)), "changed")
        try:
            _, receipt = read_file(child, "verified", True)
        except (FileNotFoundError, Stop):
            # Both files and the durable prepare record matched. No success
            # receipt: require a fresh explicit restore or independent review.
            return backup, True
        if receipt != proof(journal, version(current_st, data)):
            return backup, True
        return backup, False
    finally:
        os.close(child)


def exchange(folder, name, dest):
    api = ctypes.CDLL(None, use_errno=True).renameat2
    api.argtypes = (ctypes.c_int, ctypes.c_char_p, ctypes.c_int, ctypes.c_char_p, ctypes.c_uint)
    api.restype = ctypes.c_int
    if api(folder, name.encode("ascii"), dest, b"stage", 2) != 0:
        raise OSError(ctypes.get_errno(), "exchange")


def run(q):
    global outcome
    os.umask(0o077)
    check(sys.platform == "linux" and sys.version_info >= (3, 8)
          and os.geteuid() == os.getuid() == os.getegid() == OWNER
          and q["UID"] == "0" and q["User"] == "root" and HASH.fullmatch(q["Binding"]))
    op, name, commit = q["Op"], q["Path"], q["Commit"]
    check(op in ("siteList", "siteRead", "siteEdit", "siteUndo") and not q["Deliver"])
    folder, sig = tree()
    lock(folder)
    if op == "siteList":
        check(not commit and not name)
        sites = []
        with os.scandir(folder) as scan:
            for i, item in enumerate(scan):
                check(i < 256, "siteFull")
                if site_name(item.name) and item.is_file(follow_symlinks=False):
                    sites.append(item.name)
        return dict(Sites=sorted(sites))
    check(site_name(name) and NONCE.fullmatch(q["ID"]))
    st, old = read_file(folder, name, take_lock=True)
    current = version(st, old)
    _, values, positions, _ = parse(old)
    try:
        store = directory(folder, STORE, True)
    except FileNotFoundError:
        store = None
    items = [] if store is None else slots(store)
    reply = dict(Parent=sig, Version=current, Hash=digest(old), Size=len(old),
                 Values=values, Lines=[i+1 for i in positions])
    reply["Remaining"] = 128 - len(items)
    if op in ("siteRead", "siteEdit"):
        ambiguous = False
        for slot in items:
            state = status(store, slot, q, sig, st, old)
            if state is None:
                continue
            ambiguous = state
            if op == "siteRead":
                reply["Interrupted"] = ambiguous
                try:
                    previous(store, slot, q, sig, st, old)
                    reply["Slot"] = slot
                except (Stop, FileNotFoundError):
                    pass  # No recovery capability or ref leaks across identities.
            break
        if op == "siteRead":
            check(not commit)
            return reply
        check(not ambiguous, "sitePending")
    # Do not consume the last remaining recovery slot on an edit.
    check(len(items) < (127 if op == "siteEdit" else 128), "siteFull")
    check(q["Version"] == current, "changed")
    candidate = (render(old, q["Values"]) if op == "siteEdit"
                 else previous(store, q["Ref"], q, sig, st, old)[0])
    check(candidate != old, "siteSame")
    _, new_values, lines, _ = parse(candidate)
    check(values != new_values and structure(old) == structure(candidate), "siteSyntax")
    reply.update(Hash=digest(candidate), Size=len(candidate), NewValues=new_values,
                 NewLines=[i+1 for i in lines])
    fs = os.fstatvfs(folder)
    check(not fs.f_flag & os.ST_RDONLY, "readonly")
    check(fs.f_bavail * fs.f_frsize >= 65536 and (not fs.f_files or fs.f_favail >= 7), "space")
    check(hasattr(ctypes.CDLL(None), "renameat2"), "unsupported")
    if not commit:
        return reply
    check(q["Parent"] == sig and q["Hash"] == digest(candidate) and q["Size"] == len(candidate)
          and NONCE.fullmatch(q["Attempt"]), "changed")
    if store is None:
        os.mkdir(STORE, 0o700, dir_fd=folder)
        os.fsync(folder)
        store = directory(folder, STORE, True)
    lock(store)
    ident = q["ID"]
    os.mkdir(ident, 0o700, dir_fd=store)
    os.fsync(store)
    sub = directory(store, ident, True)
    lock(sub)
    write_new(sub, "before", old)
    staged = write_new(sub, "stage", candidate, stat.S_IMODE(st.st_mode))

    journal = prepared(q, sig, ident, signature(st, old), signature(staged, candidate))
    write_new(sub, "prepared", journal)

    def bind():
        again, signature_ = tree()
        check(signature_ == sig, "changed")
        other = directory(again, STORE, True)
        point = directory(other, ident, True)
        check(stamp(os.fstat(other)) == stamp(os.fstat(store)) and
              stamp(os.fstat(point)) == stamp(os.fstat(sub)), "changed")
        for fd in (again, other, point):
            os.close(fd)
        check(read_file(sub, "before", True)[1] == old and
              read_file(sub, "prepared", True)[1] == journal, "changed")

    def matches(dir_, leaf, expected, data, exact=False):
        actual, got = read_file(dir_, leaf)
        check(got == data and signature(actual, got) == signature(expected, data)
              and (not exact or actual.st_ctime_ns == expected.st_ctime_ns), "changed")
        return actual

    bind()
    matches(sub, "stage", staged, candidate, True)
    matches(folder, name, st, old, True)
    outcome = "unknown"
    exchange(folder, name, sub)
    try:
        os.fsync(folder)
        os.fsync(sub)
        bind()
        matches(sub, "stage", st, old)
        installed = matches(folder, name, staged, candidate)
        parse(candidate)
        after = version(installed, candidate)
        write_new(sub, "verified", proof(journal, after))
        bind()
        matches(folder, name, installed, candidate, True)
        return dict(Parent=sig, Version=after, Hash=digest(candidate), Size=len(candidate))
    except Exception:
        # Roll back only this exact pair. An unrelated concurrent edit is not ours.
        bind()
        matches(sub, "stage", st, old)
        matches(folder, name, staged, candidate)
        exchange(folder, name, sub)
        os.fsync(folder)
        os.fsync(sub)
        bind()
        matches(sub, "stage", staged, candidate)
        matches(folder, name, st, old)
        outcome = "reverted"
        raise Stop("reverted")


def main():
    req = {}
    try:
        req = json.loads(sys.stdin.buffer.readline(16384))
        check(not sys.stdin.buffer.read(1))
        reply = run(req)
    except Exception as exc:
        reason = str(exc) if isinstance(exc, Stop) else "siteUnsafe"
        if isinstance(exc, OSError):
            reason = {errno.EROFS: "readonly", errno.ENOSPC: "space", errno.EDQUOT: "quota",
                      errno.EIO: "sync", errno.EWOULDBLOCK: "siteBusy"}.get(exc.errno, reason)
        reply = dict(Error=reason if outcome == "before" else outcome,
                     Partial=False, NotCommitted=outcome == "before")
    if isinstance(req, dict) and req.get("Commit") is True:
        reply["Attempt"] = req.get("Attempt")
    print(json.dumps(reply, separators=(",", ":")))


if __name__ == "__main__":
    main()
