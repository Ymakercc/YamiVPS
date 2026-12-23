"""Single SSH exec. No argv from the UI, shell expansion, service or installation."""
import base64
import errno
import fcntl
import hashlib
import json
import os
import pwd
import re
import stat
import sys
import unicodedata

LIMIT = 16 * 1024 * 1024
TEXT = 65536
DIR = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
NEW = os.O_RDWR | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW
sent = False
touched = False


class Refused(Exception):
    pass


def require(value, code="unsafe"):
    if not value:
        raise Refused(code)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def legal(name):
    return (name and len(name.encode()) <= 255 and not name.startswith(".")
            and "\\" not in name and "/" not in name and name == name.strip()
            and not any(unicodedata.category(c).startswith("C") for c in name))


def opaque(name):
    return any(k in name.casefold() for k in (
        "password", "private", "token", "credential", "secret", "history", "authorized_keys",
        "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", ".ppk", ".kdbx", "shadow", ".pem", ".pfx", ".p12", ".key", ".db", "keystore"))


def ident(s):
    return (s.st_dev, s.st_ino, s.st_uid, s.st_gid, s.st_mode)


def rev(s, data):
    return sha(repr((ident(s), s.st_mtime_ns, s.st_ctime_ns, s.st_size, sha(data))).encode())


def walk(home, parent, writing):
    require(home.startswith("/") and home != "/" and os.path.normpath(home) == home)
    require(parent == home or parent.startswith(home + "/"))
    fd = os.open("/", DIR)
    ids = []
    parts = parent[1:].split("/")
    depth = len(home[1:].split("/"))
    for i, part in enumerate(parts, 1):
        require(part not in ("", ".", ".."))
        child = os.open(part, DIR, dir_fd=fd)
        os.close(fd)
        fd = child
        st = os.fstat(fd)
        require(st.st_uid in (0, os.geteuid()) and not st.st_mode & 0o022)
        if i >= depth:
            require(st.st_uid == os.geteuid())
            if writing:
                require(not os.listxattr(fd), "metadata")
                if i > depth:
                    require(stat.S_IMODE(st.st_mode) == 0o700)
        ids.append(ident(st))
    return fd, sha(repr(ids).encode())


def current(folder, name):
    try:
        return os.stat(name, dir_fd=folder, follow_symlinks=False)
    except FileNotFoundError:
        return None


def regular(s, cap):
    require(s and stat.S_ISREG(s.st_mode) and s.st_nlink == 1 and s.st_uid == os.geteuid())
    require(not s.st_mode & 0o7022)
    require(0 <= s.st_size <= cap, "size")


def pinned(folder, name, cap, write=False, partial=False):
    # Pin without opening special objects for data access. Reopen the exact
    # inode using procfs only after type, owner and hard-link checks.
    pin = os.open(name, os.O_PATH | os.O_NOFOLLOW, dir_fd=folder)
    before = os.fstat(pin)
    regular(before, cap)
    fd = os.open("/proc/self/fd/%d" % pin, os.O_RDWR if partial else os.O_RDONLY)
    os.close(pin)
    require(ident(os.fstat(fd)) == ident(before))
    if write:
        require(not os.listxattr(fd) and before.st_gid == os.getegid()
                and stat.S_IMODE(before.st_mode) in (0o600, 0o640, 0o644), "metadata")
    return fd, before


def checked(folder, name, cap, write=False, partial=False):
    fd, before = pinned(folder, name, cap, write, partial)
    data = readback(fd, folder, name, before)
    return fd, before, data


def readback(fd, folder, name, before):
    os.lseek(fd, 0, os.SEEK_SET)
    with os.fdopen(os.dup(fd), "rb") as stream:
        data = stream.read(before.st_size + 1)
    after = os.fstat(fd)
    linked = current(folder, name)
    require(linked and linked.st_nlink == 1 and ident(linked) == ident(before)
            and len(data) == before.st_size and rev(before, data) == rev(after, data), "changed")
    return data


def valid_text(name, data, editing):
    require(len(data) <= TEXT, "size")
    try:
        text = data.decode("utf-8")
    except UnicodeError:
        raise Refused("binary")
    require(not any(c not in "\t\r\n" and unicodedata.category(c) in ("Cc", "Cf") for c in text), "binary")
    require("PRIVATE KEY-----" not in text, "unsafe")
    if editing:
        stripped = text.replace("\r\n", "")
        require("\r" not in stripped and not ("\r\n" in text and "\n" in stripped), "format")
        require(name.lower().endswith((".txt", ".md", ".csv", ".json")), "format")
        if name.lower().endswith(".json"):
            try:
                json.loads(text, parse_constant=lambda _: require(False, "format"))
            except (ValueError, RecursionError):
                raise Refused("format")


def write_all(fd, block):
    while block:
        n = os.write(fd, block)
        require(n > 0, "storage")
        block = block[n:]


def make_file(folder, name):
    fd = os.open(name, NEW, 0o600, dir_fd=folder)
    require(os.fstat(fd).st_gid == os.getegid() and not os.listxattr(fd), "metadata")
    return fd


def listing_folder(target):
    # A listing can cross ownership boundaries, but cannot follow any links.
    # Never reuse this descriptor for a content read or a mutation.
    require(target.startswith("/") and len(target.encode()) <= 1024 and target.count("/") <= 64)
    fd = os.open("/", DIR)
    try:
        if target != "/":
            for part in target[1:].split("/"):
                require(part not in ("", ".", "..") and len(part.encode()) <= 255
                        and "\\" not in part and part.isprintable())
                child = os.open(part, DIR, dir_fd=fd)
                os.close(fd)
                fd = child
        return fd
    except BaseException:
        os.close(fd)
        raise


# Recovery storage is per parent. A slot contains exactly one unrenamed file.
# Its name commits to that file, the original directory and the SSH principal.
BIN = ".yv-quarantine"
SLOT = re.compile(r"[0-9a-f]{32}-[0-9a-f]{64}")
MAX_SLOTS = 128


def mount_id(fd):
    with open("/proc/self/fdinfo/%d" % fd, encoding="ascii") as info:
        for line in info:
            if line.startswith("mnt_id:"):
                return int(line.split()[1])
    raise Refused("unsupported")


def private_dir(parent, name, create=False):
    global touched
    if create:
        os.mkdir(name, 0o700, dir_fd=parent)
        touched = True
        os.fsync(parent)
    fd = os.open(name, DIR, dir_fd=parent)
    st = os.fstat(fd)
    try:
        require(st.st_uid == os.geteuid() and stat.S_IMODE(st.st_mode) == 0o700
                and not os.listxattr(fd) and mount_id(fd) == mount_id(parent), "metadata")
        return fd
    except BaseException:
        os.close(fd)
        raise


def bin_slots(store, listing=False):
    with os.scandir(store) as entries:
        result = []
        for item in entries:
            if listing and len(result) == 4 * MAX_SLOTS:
                return result, True
            require(listing or len(result) < MAX_SLOTS, "bin")
            result.append(item.name)
        return result, False


def bin_list(store):
    rows, skipped = [], 0
    slots, truncated = bin_slots(store, listing=True)
    for slot in slots:
        if len(rows) >= MAX_SLOTS:
            truncated = True
            break
        sub = None
        try:
            require(SLOT.fullmatch(slot), "bin")
            sub = private_dir(store, slot)
            with os.scandir(sub) as entries:
                item = next(entries, None)
                require(item is not None, "bin")
                require(next(entries, None) is None and legal(item.name)
                        and not opaque(item.name), "bin")
                st = item.stat(follow_symlinks=False)
                regular(st, LIMIT)
                at = os.fstat(sub).st_mtime_ns // 1000000
                require(0 < at <= 8640000000000000, "bin")
                rows.append(dict(Slot=slot, Name=item.name, Size=st.st_size, At=at))
        except (OSError, Refused, UnicodeError):
            skipped += 1
        finally:
            if sub is not None:
                os.close(sub)
    return dict(Trash=sorted(rows, key=lambda r: -r["At"]), Skipped=skipped, Truncated=truncated)


def rename_function():
    # libc is loaded from the current process, never from the working directory.
    import ctypes
    fn = getattr(ctypes.CDLL(None, use_errno=True), "renameat2", None)
    require(fn is not None, "unsupported")
    fn.argtypes = (ctypes.c_int, ctypes.c_char_p, ctypes.c_int, ctypes.c_char_p, ctypes.c_uint)
    fn.restype = ctypes.c_int
    return fn


def preflight_move(folder, directories):
    # The data stays on the same mount. Estimate metadata only. Quotas,
    # concurrent allocations and the actual filesystem may still refuse.
    rename_function()
    capacity = os.fstatvfs(folder)
    require(not (capacity.f_flag & os.ST_RDONLY), "readonly")
    if directories:
        require(capacity.f_bavail >= directories + 1 and
                (not capacity.f_files or capacity.f_favail >= directories), "space")


def move_once(src, dst, name, leaf=None):
    import ctypes
    fn = rename_function()
    raw = os.fsencode(name)
    if fn(src, raw, dst, os.fsencode(leaf) if leaf else raw, 1) != 0:  # RENAME_NOREPLACE
        err = ctypes.get_errno()
        if err == errno.EEXIST:
            raise Refused("exists")
        if err in (errno.ENOSYS, errno.EXDEV, errno.EINVAL, errno.EOPNOTSUPP):
            raise Refused("unsupported")
        if err in (errno.ENOSPC, errno.EDQUOT, errno.EROFS, errno.EIO):
            raise Refused(storage_code(err))
        raise Refused("storage")


def storage_code(number):
    return {errno.ENOSPC: "space", errno.EDQUOT: "quota", errno.EROFS: "readonly",
            errno.EIO: "sync"}.get(number)


def recoverable(q, home, target, parts):
    global sent
    op, commit = q["Op"], q["Commit"]
    listing = op == "bin"
    restore = op == "restore"
    require(not q["Deliver"] and parts[0] == "YamiVPS" and (listing or len(parts) >= 2))
    require(not listing or not commit)
    parent, name = (target, "") if listing else os.path.split(target)
    folder, signature = walk(home, parent, True)
    fcntl.flock(folder, fcntl.LOCK_EX | fcntl.LOCK_NB)
    root = os.open(home, DIR)
    require(mount_id(root) == mount_id(folder), "metadata")
    store = private_dir(folder, BIN) if current(folder, BIN) else None
    if listing:
        return bin_list(store) if store is not None else dict(Trash=[], Skipped=0)
    require(re.fullmatch("[0-9a-f]{64}", q["Binding"]) and re.fullmatch("[0-9a-f]{32}", q["ID"]))
    if restore:
        slot = q["Ref"]
        require(store is not None and SLOT.fullmatch(slot), "changed")
        sub = private_dir(store, slot)
        require(current(folder, name) is None, "exists")
        with os.scandir(sub) as entries:
            item = next(entries, None)
            require(item and item.name == name and next(entries, None) is None, "changed")
    elif store is not None:
        require(len(bin_slots(store)[0]) < MAX_SLOTS, "bin")
    preflight_move(folder, 0 if restore else (2 if store is None else 1))
    src = sub if restore else folder
    fd, before, data = checked(src, name, LIMIT, True)
    fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    require(mount_id(fd) == mount_id(folder) and b"PRIVATE KEY-----" not in data)
    fingerprint = sha(data)
    version = rev(before, data)
    nonce = slot[:32] if restore else q["ID"]
    proof = sha(repr((nonce, q["Binding"], signature, target, ident(before),
                      before.st_mtime_ns, before.st_size, fingerprint)).encode())
    if restore:
        require(slot == nonce + "-" + proof, "changed")
    else:
        slot = nonce + "-" + proof
    result = dict(Parent=signature, Hash=fingerprint, Size=len(data), Version=version)
    if not commit:
        return dict(result, Slot=slot)
    require(q["Parent"] == signature and q["Version"] == version and q["Hash"] == fingerprint
            and q["Size"] == len(data) and q["Ref"] == slot, "changed")
    if not restore:
        if store is None:
            store = private_dir(folder, BIN, True)
        require(current(store, slot) is None, "exists")
        sub = private_dir(store, slot, True)
    dst = folder if restore else sub

    def recheck_tree():
        again, sig = walk(home, parent, True)
        require(sig == signature and mount_id(again) == mount_id(folder), "changed")
        now_store = private_dir(again, BIN)
        now_sub = private_dir(now_store, slot)
        require(ident(os.fstat(now_store)) == ident(os.fstat(store))
                and ident(os.fstat(now_sub)) == ident(os.fstat(sub)), "changed")

    os.fsync(fd)
    os.fsync(folder)
    os.fsync(sub)
    recheck_tree()
    require(current(dst, name) is None, "exists")
    require(readback(fd, src, name, before) == data and not os.listxattr(fd), "changed")
    # No overwrite, cross-device copy, unlink or automatic retry on any failure.
    sent = True
    try:
        move_once(src, dst, name)
    except Refused as err:
        # Only these specific precondition failures prove no rename occurred.
        if str(err) in ("exists", "unsupported", "space", "quota", "readonly"):
            sent = False
        raise
    os.fsync(src)
    os.fsync(dst)
    recheck_tree()
    _, after, verified = checked(dst, name, LIMIT, True)
    require(ident(after) == ident(before) and after.st_mtime_ns == before.st_mtime_ns
            and verified == data and current(src, name) is None, "changed")
    result["Version"] = rev(after, verified)
    if restore:
        # Only remove the empty reservation, never data or the quarantine store.
        os.rmdir(slot, dir_fd=store)
        os.fsync(store)
    return result


LARGE = 1 << 30
CHUNK = 128 * 1024


def stream_version(st, digest):
    return sha(repr((ident(st), st.st_mtime_ns, st.st_ctime_ns, st.st_size, digest)).encode())


def scan(fd, folder, name, before, sink=None):
    # Keep enough overlap to recognise a key marker split across short reads.
    size = before.st_size
    os.lseek(fd, 0, os.SEEK_SET)
    h, tail = hashlib.sha256(), b""
    while size:
        block = os.read(fd, min(size, CHUNK))
        require(block, "changed")
        require(b"PRIVATE KEY-----" not in tail + block)
        tail = (tail + block)[-15:]
        h.update(block)
        if sink is not None:
            write_all(sink, block)
        size -= len(block)
    require(not os.read(fd, 1), "changed")
    value = h.hexdigest()
    # An unpublished O_TMPFILE has no path and no hard links.
    checks = (os.fstat(fd),) if name is None else (os.fstat(fd), current(folder, name))
    for check in checks:
        require(check and check.st_nlink == (0 if name is None else 1) and
                stream_version(before, value) == stream_version(check, value), "changed")
    return value


def same_folder(home, directory, signature, folder, writing=True):
    other, key = walk(home, directory, writing)
    try:
        require(key == signature and mount_id(folder) == mount_id(other), "changed")
    finally:
        os.close(other)


def reserve(folder, remaining):
    preflight_move(folder, 0)
    space = os.fstatvfs(folder)
    require(space.f_bavail * space.f_frsize >= remaining and
            (not space.f_files or space.f_favail), "space")


def handoff(q, home, src_path):
    global sent
    dst_path, op = q["Destination"], q["Op"]
    prefix = home + "/YamiVPS/"
    require(not q["Deliver"] and src_path.startswith(prefix) and dst_path.startswith(prefix)
            and len(dst_path.encode()) <= 1024 and src_path != dst_path
            and all(legal(p) and not opaque(p) for p in dst_path[len(prefix):].split("/"))
            and re.fullmatch("[0-9a-f]{32}", q["ID"]))
    old, name = os.path.split(src_path)
    new, leaf = os.path.split(dst_path)
    require(op == "copy" or (op == "rename" and old == new)
            or (op == "move" and old != new and name == leaf))
    src, a = walk(home, old, True)
    dst, b = (src, a) if old == new else walk(home, new, True)
    root = os.open(home, DIR)
    require(mount_id(src) == mount_id(dst) == mount_id(root), "metadata")
    for directory in {src, dst}:
        fcntl.flock(directory, fcntl.LOCK_EX | fcntl.LOCK_NB)
    require(current(dst, leaf) is None, "exists")
    fd, before = pinned(src, name, LARGE, True)
    require(mount_id(fd) == mount_id(src), "metadata")
    fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    checksum = scan(fd, src, name, before)
    sig = sha(repr((a, b, op, src_path, dst_path)).encode())
    result = dict(Parent=sig, Size=before.st_size, Hash=checksum,
                  Version=stream_version(before, checksum))
    if op == "copy":
        require(hasattr(os, "O_TMPFILE"), "unsupported")
        reserve(dst, before.st_size)
    else:
        preflight_move(dst, 0)
    if not q["Commit"]:
        return result
    require(all(q[k] == v for k, v in result.items()), "changed")

    def check_dirs():
        same_folder(home, old, a, src)
        same_folder(home, new, b, dst)

    check_dirs()
    expected = before
    if op == "copy":
        # No visible partial copy, including on crash or ENOSPC. Publish from
        # this descriptor only after readback. No path-based cleanup.
        try:
            part = os.open(".", os.O_TMPFILE | os.O_RDWR, 0o600, dir_fd=dst)
        except OSError as error:
            if error.errno in (errno.EOPNOTSUPP, errno.EISDIR, errno.EINVAL):
                raise Refused("unsupported")
            raise
        require(scan(fd, src, name, before, part) == checksum, "changed")
        os.fsync(part)
        expected = os.fstat(part)
        require(expected.st_uid == os.geteuid() and expected.st_gid == os.getegid()
                and expected.st_size == before.st_size and mount_id(part) == mount_id(dst)
                and stat.S_IMODE(expected.st_mode) == 0o600 and not os.listxattr(part)
                and scan(part, dst, None, expected) == checksum, "changed")
    os.fsync(fd)
    os.fsync(src)
    os.fsync(dst)
    check_dirs()
    now = current(src, name)
    require(now and now.st_nlink == 1 and not os.listxattr(fd)
            and stream_version(now, checksum) == result["Version"], "changed")
    require(current(dst, leaf) is None, "exists")
    sent = True
    if op == "copy":
        try:
            os.link("/proc/self/fd/%d" % part, leaf, dst_dir_fd=dst, follow_symlinks=True)
        except FileExistsError:
            sent = False
            raise Refused("exists")
    else:
        move_once(src, dst, name, leaf)
        os.fsync(src)
    os.fsync(dst)
    check_dirs()
    final, after = pinned(dst, leaf, LARGE, True)
    require(ident(after) == ident(expected) and after.st_mtime_ns == expected.st_mtime_ns
            and scan(final, dst, leaf, after) == checksum, "changed")
    if op != "copy":
        require(current(src, name) is None, "changed")
    if op == "copy":
        require(scan(fd, src, name, before) == checksum, "changed")
    result["Version"] = stream_version(after, checksum)
    return result


def large_file(q, stream, home, target, folder, signature):
    global sent, touched
    op = q["Op"]
    parent, name = os.path.split(target)
    total = q["Size"]
    require(LIMIT < total <= LARGE, "size")
    require(q["Parent"] == signature and re.fullmatch("[0-9a-f]{32}", q["ID"]), "changed")
    root = os.open(home, DIR)
    require(mount_id(root) == mount_id(folder), "metadata")
    if op == "download":
        require(q["Deliver"] and not q["Commit"])
        fd, st = pinned(folder, name, LARGE)
        fcntl.flock(fd, fcntl.LOCK_SH | fcntl.LOCK_NB)
        require(st.st_size == total and mount_id(fd) == mount_id(folder)
                and stream_version(st, q["Hash"]) == q["Version"], "changed")
        same_folder(home, parent, signature, folder, False)
        require(scan(fd, folder, name, st, sys.stdout.fileno()) == q["Hash"], "changed")
        same_folder(home, parent, signature, folder, False)
        return None
    require(op in ("upload", "resume") and q["Commit"] and not q["Deliver"])
    temp = ".yv-part-" + q["ID"]
    require(current(folder, name) is None, "exists")
    offset = q["Offset"]
    require(0 <= offset <= total and (op == "resume" or offset == 0), "changed")
    reserve(folder, total - offset)
    same_folder(home, parent, signature, folder)
    if op == "resume":
        part, meta = pinned(folder, temp, LARGE, True, True)
        fcntl.flock(part, fcntl.LOCK_EX | fcntl.LOCK_NB)
        require(meta.st_size == offset and stat.S_IMODE(meta.st_mode) == 0o600
                and mount_id(part) == mount_id(folder)
                and stream_version(meta, scan(part, folder, temp, meta)) == q["Part"], "changed")
    else:
        part = make_file(folder, temp)
        fcntl.flock(part, fcntl.LOCK_EX | fcntl.LOCK_NB)
    touched = True
    os.lseek(part, offset, os.SEEK_SET)
    left = total - offset
    while left:
        data = stream.read(min(left, CHUNK))
        require(data, "partial")
        write_all(part, data)
        left -= len(data)
    require(not stream.read(1), "changed")
    os.fsync(part)
    ready = os.fstat(part)
    regular(ready, LARGE)
    require(ready.st_size == total and stat.S_IMODE(ready.st_mode) == 0o600
            and not os.listxattr(part) and scan(part, folder, temp, ready) == q["Hash"], "changed")
    same_folder(home, parent, signature, folder)
    require(current(folder, name) is None, "exists")
    sent = True
    move_once(folder, folder, temp, name)
    os.fsync(folder)
    same_folder(home, parent, signature, folder)
    fd, final = pinned(folder, name, LARGE, True)
    require(ident(final) == ident(ready) and final.st_size == total
            and scan(fd, folder, name, final) == q["Hash"], "changed")
    return dict(Parent=signature, Size=total, Hash=q["Hash"], Version=stream_version(final, q["Hash"]))


def run(q, stream):
    global sent, touched
    os.umask(0o077)
    require(sys.platform == "linux" and sys.version_info >= (3, 8), "unsupported")
    principal = pwd.getpwuid(os.geteuid())
    require(q["User"] == principal.pw_name and str(os.geteuid()) == q["UID"]
            and (q["User"] == "root") == (os.geteuid() == 0))
    home = principal.pw_dir
    op, target, commit = q["Op"], q["Path"], q["Commit"]
    if op == "list":
        require(os.geteuid() == 0 and not commit and not q["Deliver"])
        target = target or home
        folder = listing_folder(target)
        rows, truncated = [], False
        try:
            with os.scandir(folder) as entries:
                for index, item in enumerate(entries):
                    if index >= 500:
                        truncated = True
                        break
                    name = item.name
                    if not name.isprintable() or "\\" in name or len(name.encode()) > 255:
                        truncated = True
                        continue
                    try:
                        st = item.stat(follow_symlinks=False)
                    except OSError:
                        truncated = True
                        continue
                    rows.append(dict(Name=name, Directory=stat.S_ISDIR(st.st_mode),
                                     Link=stat.S_ISLNK(st.st_mode), Mode=stat.filemode(st.st_mode),
                                     Bytes=st.st_size, Modified=st.st_mtime_ns // 1000000))
        finally:
            os.close(folder)
        rows.sort(key=lambda item: (not item["Directory"], item["Name"]))
        return dict(Listing=dict(Path=target, Rows=rows, Truncated=truncated))
    require(target.startswith(home + "/") and len(target.encode()) <= 1024)
    parts = target[len(home)+1:].split("/")
    require(all(legal(p) and not opaque(p) for p in parts))
    if op in ("bin", "quarantine", "restore"):
        return recoverable(q, home, target, parts)
    if op in ("copy", "move", "rename"):
        return handoff(q, home, target)
    edit = op in ("replace", "rollback")
    writing = edit or op in ("mkdir", "upload", "resume")
    require(writing or op in ("preview", "download"))
    require(not writing or (parts[0] == "YamiVPS" and (len(parts) > 1 or op == "mkdir")))
    require(not commit or writing)
    parent, name = os.path.split(target)
    folder, signature = walk(home, parent, writing)
    if writing:
        fcntl.flock(folder, fcntl.LOCK_EX | fcntl.LOCK_NB)
        os.fsync(folder)
    if q["Parent"]:
        require(q["Parent"] == signature, "changed")
    require(not commit or q["Parent"] == signature, "changed")
    result = {"Parent": signature}
    if q.get("Stream") and not commit and not q.get("Deliver"):
        require(op in ("upload", "resume") and LIMIT < q["Size"] <= LARGE, "size")
        reserve(folder, q["Size"] if op == "upload" else 0)
    elif q.get("Stream"):
        return large_file(q, stream, home, target, folder, signature)
    if op == "download" and not q.get("Deliver"):
        fd, st = pinned(folder, name, LARGE)
        checksum = scan(fd, folder, name, st)
        result.update(Version=stream_version(st, checksum), Hash=checksum, Size=st.st_size)
        if q["Version"]:
            require(result["Version"] == q["Version"], "changed")
        return result
    if op in ("preview", "download") or edit:
        fd, st, original = checked(folder, name, LIMIT if op == "download" else TEXT, edit)
        version = rev(st, original)
        if q["Version"] or edit:
            require(q["Version"] == version, "changed")
        result.update(Version=version, Hash=sha(original), Size=len(original))
        require(b"PRIVATE KEY-----" not in original)
        if op != "download":
            valid_text(name, original, edit)
        if not commit and (op != "download" or q.get("Deliver")):
            result["Body"] = base64.b64encode(original).decode()
        if not writing:
            return result
        require(name.lower().endswith((".txt", ".md", ".csv", ".json")), "format")
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    else:
        require(current(folder, name) is None, "exists")
    require(re.fullmatch("[0-9a-f]{32}", q["ID"]))
    temp = ".yv-part-" + q["ID"]
    offset = 0
    if op == "resume":
        if not commit:
            part, meta = pinned(folder, temp, LARGE, True, True)
            require(stat.S_IMODE(meta.st_mode) == 0o600)
            value = scan(part, folder, temp, meta)
            result.update(Offset=meta.st_size, Prefix=value, Part=stream_version(meta, value))
            return result
        part, meta, prefix = checked(folder, temp, LIMIT, True, True)
        fcntl.flock(part, fcntl.LOCK_EX | fcntl.LOCK_NB)
        require(stat.S_IMODE(meta.st_mode) == 0o600)
        offset = len(prefix)
        result.update(Offset=offset, Prefix=sha(prefix), Part=rev(meta, prefix))
        if commit:
            require(q["Part"] == result["Part"] and offset == q["Offset"], "changed")
    if op == "rollback":
        require(re.fullmatch("[0-9a-f]{32}", q["Ref"]))
        _, _, restore = checked(folder, ".yv-backup-" + q["Ref"], TEXT, True)
        require(sha(restore) == q["Before"], "changed")
        valid_text(name, restore, True)
        if not commit:
            result["Backup"] = base64.b64encode(restore).decode()
    if not commit:
        return result

    def recheck():
        again, key = walk(home, parent, True)
        os.close(again)
        require(key == signature, "changed")
        if edit:
            now = os.fstat(fd)
            require(not os.listxattr(fd) and rev(now, readback(fd, folder, name, now)) == version, "changed")
        else:
            require(current(folder, name) is None, "exists")

    recheck()
    if op == "mkdir":
        sent = True
        os.mkdir(name, 0o700, dir_fd=folder)
        os.fsync(folder)
        child = os.open(name, DIR, dir_fd=folder)
        require(stat.S_IMODE(os.fstat(child).st_mode) == 0o700 and not os.listxattr(child))
        return result
    total = q["Size"]
    require(offset <= total <= (TEXT if edit else LIMIT), "size")
    if op != "resume":
        part = make_file(folder, temp)
    else:
        require(not os.listxattr(part) and readback(part, folder, temp, meta) == prefix, "changed")
    touched = True
    os.lseek(part, offset, os.SEEK_SET)
    left = total-offset
    while left:
        blob = stream.read(min(left, 65536))
        require(blob, "partial")
        write_all(part, blob)
        left -= len(blob)
    require(not stream.read(1), "changed")
    if edit:
        os.fchmod(part, stat.S_IMODE(st.st_mode))
    os.fsync(part)
    candidate = readback(part, folder, temp, os.fstat(part))
    require(b"PRIVATE KEY-----" not in candidate)
    require(sha(candidate) == q["Hash"] and len(candidate) == total, "changed")
    if edit:
        valid_text(name, candidate, True)
        if op == "rollback":
            require(candidate == restore, "changed")
        backup = ".yv-backup-" + q["ID"]
        bk = make_file(folder, backup)
        write_all(bk, original)
        os.fsync(bk)
        require(readback(bk, folder, backup, os.fstat(bk)) == original, "storage")
        os.fsync(folder)
    recheck()
    ready = os.fstat(part)
    regular(ready, LIMIT)
    require(ready.st_gid == os.getegid() and stat.S_IMODE(ready.st_mode) ==
            (stat.S_IMODE(st.st_mode) if edit else 0o600), "metadata")
    require(not os.listxattr(part) and readback(part, folder, temp, ready) == candidate, "changed")
    recheck()
    sent = True
    if edit:
        os.replace(temp, name, src_dir_fd=folder, dst_dir_fd=folder)
    else:
        os.link(temp, name, src_dir_fd=folder, dst_dir_fd=folder, follow_symlinks=False)
        os.unlink(temp, dir_fd=folder)
    os.fsync(folder)
    _, final, data = checked(folder, name, LIMIT, True)
    require(data == candidate and ident(final) == ident(os.fstat(part)))
    if edit:
        require((final.st_mode, final.st_uid, final.st_gid) == (st.st_mode, st.st_uid, st.st_gid))
    return dict(Parent=signature, Size=total, Hash=sha(data), Version=rev(final, data))


if __name__ == "__main__":
    req = {}
    try:
        req = json.loads(sys.stdin.buffer.readline(16384))
        reply = run(req, sys.stdin.buffer)
    except Exception as exc:
        code = str(exc) if isinstance(exc, Refused) else "storage" if touched else "unsafe"
        if isinstance(exc, OSError) and isinstance(req, dict) and (req.get("Stream") or req.get("Op") in ("copy", "move", "rename", "quarantine", "restore", "bin")):
            code = storage_code(exc.errno) or code
        reply = {"Error": "unknown" if sent else code, "Partial": touched}
        if sent and req.get("Op") in ("quarantine", "restore"):
            reply["Reason"] = code if code in ("space", "quota", "readonly", "sync") else "check"
        if not sent:
            reply["NotCommitted"] = True
    if isinstance(req, dict) and req.get("Commit") is True:
        reply["Attempt"] = req.get("Attempt")
    if isinstance(req, dict) and req.get("Stream") and req.get("Deliver"):
        sys.exit(0 if reply is None else 1)
    print(json.dumps(reply, separators=(",", ":")))
