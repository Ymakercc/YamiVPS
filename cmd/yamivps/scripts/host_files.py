"""Preview, edit and transfer files that the signed-in account can reach.

One request per SSH exec: a JSON line on stdin, then raw bytes. The program is
fixed. Names never become shell text or arguments. This file is the only place
that decides which paths may be read or written. nginx_sites.py is appended to
it, so both use the same rules and the same backups.
"""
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
import time
import unicodedata

TEXT = 1 << 20
SMALL = 16 << 20
LARGE = 1 << 30
CHUNK = 128 * 1024
MAX_FILES = 2000
KEEP = 20
WALK = os.O_PATH | os.O_DIRECTORY | os.O_NOFOLLOW
DIR = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
NEW = os.O_RDWR | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW
MARK = b"PRIVATE KEY-----"
ID = re.compile("[0-9a-f]{32}")
SLOT = re.compile("[0-9]{13}-[0-9a-f]{32}")
sent = False  # the target may have changed, so a failure is no longer a refusal
kept = False  # an unfinished upload stays for a later resume


class Refused(Exception):
    pass


def require(value, code):
    if not value:
        raise Refused(code)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def root():
    return os.geteuid() == 0


def ident(s):
    return (s.st_dev, s.st_ino, s.st_uid, s.st_gid, s.st_mode)


def version(s, digest):
    return sha(repr((ident(s), s.st_mtime_ns, s.st_ctime_ns, s.st_size, digest)).encode())


def unchanged(a, b):
    return b is not None and version(a, "") == version(b, "")


# ---- Which paths ----

def legal(name):
    return (name not in ("", ".", "..") and len(name.encode()) <= 255 and "/" not in name and "\\" not in name
            and not any(unicodedata.category(c) in ("Cc", "Cf", "Cs") for c in name))


def checked_path(path):
    require(path.startswith("/") and path != "/" and len(path.encode()) <= 1024
            and path.count("/") <= 64 and all(legal(p) for p in path[1:].split("/")), "path")
    require(path.split("/")[1] not in ("proc", "sys", "dev", "run"), "special")
    require("/.yv-quarantine/" not in path + "/", "special")
    return path


KEY_NAME = re.compile(r"id_(?:rsa|dsa|ecdsa|ed25519|xmss)(?:_sk)?(?:[._-].*)?|ssh_host_.*_key|keystore|secring\.gpg"
                      r"|.*\.(?:key|ppk|p12|pfx|kdbx?|jks|keystore)", re.I)


def secret(path):
    """Private keys and password hashes are never shown or downloaded."""
    folder, name = os.path.split(path)
    require(not KEY_NAME.fullmatch(name) or name.lower().endswith(".pub"), "key")
    require("/private-keys-v1.d/" not in path and not path.startswith("/etc/wireguard/"), "key")
    require(folder not in ("/etc", "/var/backups") or not re.fullmatch(r"g?shadow.*", name), "key")


def not_shadow(st):
    # The same file under another name.
    for known in ("/etc/shadow", "/etc/gshadow"):
        try:
            real = os.stat(known)
        except OSError:
            continue
        require((real.st_dev, real.st_ino) != (st.st_dev, st.st_ino), "key")


# A mistake here can lock the person out or stop the server from booting.
SYSTEM = tuple("/etc/" + p for p in (
    "ssh sudoers sudoers.d sudo.conf doas.conf pam.d pam.conf security polkit-1 selinux "
    "passwd passwd- group group- shadow shadow- gshadow gshadow- subuid subgid shells login.defs nsswitch.conf "
    "fstab crypttab network netplan NetworkManager systemd/network systemd/resolved.conf systemd/networkd.conf "
    "dhcp dhcpcd.conf resolv.conf hosts.allow hosts.deny nftables.conf nftables.d iptables ufw firewalld "
    "default/ufw default/ssh wireguard ld.so.conf ld.so.conf.d ld.so.preload default/grub default/grub.d "
    "grub.d grub2.cfg initramfs-tools dracut.conf dracut.conf.d cloud").split())
SSH_UNIT = re.compile(r"/systemd/(?:system|user)/(?:ssh|sshd)(?:[@.][^/]*)?(?:/|$)")
ROOT_ZONE = ("/etc", "/var/www", "/srv", "/opt", "/home", "/usr/local", "/root", "/mnt", "/media", "/data", "/www",
             "/app", "/var/lib/docker/volumes")


def inside(path, folders):
    return any(path == f or path.startswith(f + "/") for f in folders)


def write_block(path, home):
    """Why this path is view-only here, or an empty string."""
    parts = path[1:].split("/")
    if (inside(path, SYSTEM) or parts[0] == "boot" or ".ssh" in parts or ".gnupg" in parts or SSH_UNIT.search(path)
            or inside(path, ("/var/lib/yamivps", home + "/.local/share/yamivps"))):
        return "system"
    if any(p.startswith(".yv-") for p in parts):
        return "special"
    return "zone" if root() and not inside(path, ROOT_ZONE + (home,)) else ""


# ---- Opening ----

def look(folder, name):
    try:
        return os.stat(name, dir_fd=folder, follow_symlinks=False)
    except FileNotFoundError:
        return None


def step(folder, name):
    try:
        return os.open(name, WALK, dir_fd=folder)
    except OSError as error:
        if error.errno in (errno.ENOTDIR, errno.ELOOP):
            st = look(folder, name)
            raise Refused("link" if st and stat.S_ISLNK(st.st_mode) else "missing")
        raise


def enter(path):
    """Open a directory level by level. A link at any level is refused."""
    fd = os.open("/", WALK)
    ids = []
    try:
        for part in path[1:].split("/") if path != "/" else ():
            child = step(fd, part)
            os.close(fd)
            fd = child
            ids.append(ident(os.fstat(fd)))
        return fd, sha(repr(ids).encode())
    except BaseException:
        os.close(fd)
        raise


def for_writing(folder):
    require(os.access(".", os.W_OK | os.X_OK, dir_fd=folder), "denied")
    fd = os.open(".", DIR, dir_fd=folder)
    fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    return fd


def replaceable(st):
    """Why an existing file cannot be replaced without losing something."""
    if st.st_nlink != 1:
        return "hardlink"
    if st.st_mode & 0o7000:
        return "metadata"
    return "" if root() or st.st_uid == os.geteuid() else "owner"


def open_file(folder, name, cap, writing=False, flags=os.O_RDONLY):
    # Look at the object before opening it for data, so that a device or a
    # pipe is never opened. Then reopen exactly the same inode.
    try:
        pin = os.open(name, os.O_PATH | os.O_NOFOLLOW, dir_fd=folder)
    except FileNotFoundError:
        raise Refused("missing")
    try:
        st = os.fstat(pin)
        require(not stat.S_ISLNK(st.st_mode), "link")
        require(stat.S_ISREG(st.st_mode), "special")
        require(st.st_size <= cap, "large")
        not_shadow(st)
        if writing:
            require(not replaceable(st), replaceable(st))
        return os.open("/proc/self/fd/%d" % pin, flags), st
    finally:
        os.close(pin)


def write_all(fd, block):
    while block:
        block = block[os.write(fd, block):]


def scan(fd, st, sink=None):
    """Hash one file, refuse key material and prove it did not change."""
    os.lseek(fd, 0, os.SEEK_SET)
    h, tail, left = hashlib.sha256(), b"", st.st_size
    while left:
        block = os.read(fd, min(left, CHUNK))
        require(block, "changed")
        require(MARK not in tail + block, "key")
        tail = (tail + block)[1 - len(MARK):]
        h.update(block)
        if sink is not None:
            write_all(sink, block)
        left -= len(block)
    require(not os.read(fd, 1) and unchanged(st, os.fstat(fd)), "changed")
    return h.hexdigest()


def text_of(data):
    try:
        text = data.decode("utf-8")
    except UnicodeError:
        raise Refused("binary")
    # Direction marks can make a line read differently from what it does.
    require(not any(unicodedata.category(c) == "Cc" and c not in "\t\r\n\f"
                    or c in "\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069" for c in text), "binary")
    return text


def is_json(text):
    try:
        json.loads(text)
        return True
    except (ValueError, RecursionError):
        return False


def valid_edit(name, old, new):
    text = text_of(new)
    rest = text.replace("\r\n", "")
    require("\r" not in rest and not ("\r\n" in text and "\n" in rest), "newline")
    if name.lower().endswith(".json"):
        require(is_json(text) or not is_json(text_of(old)), "json")


# ---- Backups ----

def home_dir():
    return os.path.realpath(pwd.getpwuid(os.geteuid()).pw_dir)


def store(path, create=False):
    """The private folder with earlier versions of one file, or None."""
    base, ours = ("/var/lib", ["yamivps", "backups"]) if root() else (home_dir(), [".local", "share", "yamivps", "backups"])
    fd, _ = enter(base)
    names = ours + [sha(path.encode())[:40]]
    private = False
    for name in names:
        private = private or name == "yamivps"
        if look(fd, name) is None:
            if not create:
                os.close(fd)
                return None
            os.mkdir(name, 0o700, dir_fd=fd)
        child = os.open(name, DIR, dir_fd=fd)
        os.close(fd)
        fd = child
        st = os.fstat(fd)
        require(st.st_uid == os.geteuid() and not st.st_mode & (0o077 if private else 0o002), "backup")
    if create and look(fd, "path") is None:
        note = os.open("path", NEW, 0o600, dir_fd=fd)
        write_all(note, path.encode() + b"\n")
        os.close(note)
    return fd


def copies(path):
    folder = store(path)
    if folder is None:
        return []
    found = []
    for name in os.listdir(folder):
        st = look(folder, name) if SLOT.fullmatch(name) else None
        if st and stat.S_ISREG(st.st_mode):
            found.append(dict(Slot=name, Size=st.st_size, At=int(name[:13])))
    os.close(folder)
    return sorted(found, key=lambda c: c["Slot"], reverse=True)


def room(folder, size):
    space = os.fstatvfs(folder)
    require(not space.f_flag & os.ST_RDONLY, "readonly")
    require(space.f_bavail * space.f_frsize >= size + 65536 and (not space.f_files or space.f_favail), "space")


def back_up(path, fd, st, nonce):
    folder = store(path, True)
    room(folder, st.st_size)
    newest = copies(path)[:1]
    stamp = max(int(time.time() * 1000), newest[0]["At"] + 1 if newest else 0)
    name = "%013d-%s" % (stamp, nonce)
    temp = name + ".part"
    out = os.open(temp, NEW, 0o600, dir_fd=folder)
    try:
        digest = scan(fd, st, out)
        os.fsync(out)
        require(scan(out, os.fstat(out)) == digest, "backup")
        os.rename(temp, name, src_dir_fd=folder, dst_dir_fd=folder)
    except BaseException:
        os.unlink(temp, dir_fd=folder)
        raise
    finally:
        os.close(out)
    os.fsync(folder)
    os.close(folder)
    return digest


def prune(path):
    # Keep the newest 20, and stop large files from filling the disk.
    folder, total = store(path), 0
    for i, item in enumerate(copies(path)):
        total += item["Size"]
        if i >= KEEP or i and total > LARGE:
            os.unlink(item["Slot"], dir_fd=folder)
    os.close(folder)


# ---- Writing ----

def attributes(fd):
    try:
        return {n: os.getxattr(fd, n) for n in os.listxattr(fd)}
    except OSError as error:
        if error.errno in (errno.EOPNOTSUPP, errno.ENOSYS):
            return {}
        raise


def dress_like(part, fd, st):
    """Give the replacement the owner, group, ACL, attributes and mode of the original."""
    try:
        now = os.fstat(part)
        if (now.st_uid, now.st_gid) != (st.st_uid, st.st_gid):
            os.fchown(part, st.st_uid if root() else -1, st.st_gid)
        want, have = attributes(fd), attributes(part)
        for name in have.keys() - want.keys():
            os.removexattr(part, name)
        for name, value in want.items():
            if have.get(name) != value:
                os.setxattr(part, name, value)
        os.fchmod(part, stat.S_IMODE(st.st_mode))
        now = os.fstat(part)
        same = (now.st_uid, now.st_gid, now.st_mode) == (st.st_uid, st.st_gid, st.st_mode) and attributes(part) == want
    except OSError:
        same = False
    require(same, "metadata")


def dress_new(fd, folder, bits):
    """A new object belongs to whoever owns the directory, and is never writable by everyone."""
    parent = os.fstat(folder)
    if root():
        os.fchown(fd, parent.st_uid, parent.st_gid)
    os.fchmod(fd, stat.S_IMODE(parent.st_mode) & bits & ~0o002 | (0o700 if bits & 0o100 else 0o600))


def make_folder(folder, name, mode=None):
    global sent
    os.mkdir(name, 0o700, dir_fd=folder)
    sent = True
    child = os.open(name, DIR, dir_fd=folder)
    if mode is None:
        dress_new(child, folder, 0o777)
    os.fsync(child)
    return child


def take(stream, size):
    while size:
        block = stream.read(min(size, CHUNK))
        require(block, "partial")
        size -= len(block)
        yield block


def publish(folder, temp, name):
    global sent
    try:
        os.link(temp, name, src_dir_fd=folder, dst_dir_fd=folder, follow_symlinks=False)
    except FileExistsError:
        raise Refused("exists")
    except OSError as error:
        if error.errno not in (errno.EPERM, errno.EOPNOTSUPP, errno.ENOSYS, errno.EMLINK):
            raise
        import ctypes  # a filesystem without hard links
        move = getattr(ctypes.CDLL(None, use_errno=True), "renameat2", None)
        require(move is not None, "unsupported")
        if move(folder, os.fsencode(temp), folder, os.fsencode(name), 1) != 0:
            raise OSError(ctypes.get_errno(), "rename")
        return
    sent = True
    os.unlink(temp, dir_fd=folder)


def put(folder, name, path, old, blocks, digest, nonce, recheck, part=None, resumable=False, check=None):
    """Write beside the target, verify, back up the original, then swap in one step."""
    global sent, kept
    temp = ".yv-part-" + nonce
    if part is None:
        part = os.open(temp, NEW, 0o600, dir_fd=folder)
    before = sent
    try:
        for block in blocks:
            write_all(part, block)
        os.fsync(part)
        require(scan(part, os.fstat(part)) == digest, "changed")
        if check:
            os.lseek(part, 0, os.SEEK_SET)
            with os.fdopen(os.dup(part), "rb") as again:
                check(again.read())
        if old:
            dress_like(part, *old)
            back_up(path, *old, nonce)
        else:
            dress_new(part, folder, 0o666)
        os.fsync(part)
        ready = os.fstat(part)
        now = look(folder, name)
        require(unchanged(old[1], now) if old else now is None, "changed" if old else "exists")
        recheck()
        try:
            if old:
                os.replace(temp, name, src_dir_fd=folder, dst_dir_fd=folder)
            else:
                publish(folder, temp, name)
        except OSError as error:
            sent = sent or error.errno == errno.EIO
            raise
        sent = True
        os.fsync(folder)
        final = look(folder, name)
        require(final and ident(final) == ident(ready) and final.st_size == ready.st_size, "changed")
        if old:
            prune(path)
        return version(final, digest)
    except BaseException as error:
        if sent == before:
            if resumable and str(error) == "partial":
                kept = True
            else:
                try:
                    os.unlink(temp, dir_fd=folder)
                except OSError:
                    kept = True
        raise
    finally:
        os.close(part)


# ---- Many files at once ----

def manifest(q, stream, home):
    size = q["Manifest"]
    require(type(size) is int and 2 <= size <= 1 << 20, "batch")
    raw = b"".join(take(stream, size))
    rows = json.loads(raw)
    require(isinstance(rows, list) and 0 < len(rows) <= MAX_FILES, "batch")
    files, folders, total = set(), set(), 0
    for row in rows:
        name, length = row[0], row[1]
        require(isinstance(name, str) and type(length) is int and 0 <= length <= LARGE, "batch")
        path = checked_path(q["Path"].rstrip("/") + "/" + name)
        block = write_block(path, home)
        require(not block, block)
        require(name not in files, "batch")
        files.add(name)
        parts = name.split("/")
        folders.update("/".join(parts[:i]) for i in range(1, len(parts)))
        total += length
    require(not files & folders and total <= LARGE and total == q["Size"], "batch")
    return raw, sorted(rows, key=lambda r: os.path.split(r[0]))


def descend(base, relative, create=False):
    fd = os.dup(base)
    for part in relative.split("/") if relative else ():
        if look(fd, part) is None:
            if not create:
                os.close(fd)
                return None
            child = make_folder(fd, part)
        else:
            child = step(fd, part)
        os.close(fd)
        fd = child
    return fd


def existing(base, rows):
    """What is there now, without reading any content."""
    state, folder, last = [], None, None
    for row in rows:
        directory, name = os.path.split(row[0])
        if directory != last:
            if folder is not None:
                os.close(folder)
            folder, last = descend(base, directory), directory
        st = look(folder, name) if folder is not None else None
        if st is not None:
            fd, st = open_file(folder, name, LARGE, True)
            os.close(fd)
        state.append(st)
    if folder is not None:
        os.close(folder)
    return state


def batch(q, stream, home, folder, signature, recheck):
    raw, rows = manifest(q, stream, home)
    state = existing(folder, rows)
    proof = sha(repr([version(s, "") if s else "" for s in state]).encode())
    old = [r[0] for r, s in zip(rows, state) if s]
    result = dict(Parent=signature, Version=proof)
    if not q["Commit"]:
        room(folder, q["Size"])
        return dict(result, Count=len(old), Names=old[:20])
    require(q["Version"] == proof and sha(raw) == q["Hash"], "changed")
    versions, done = [], 0
    # Content arrives in the order of the manifest as sent.
    known = {r[0]: s for r, s in zip(rows, state)}
    for name, length, digest in json.loads(raw):
        try:
            directory, leaf = os.path.split(name)
            spot = descend(folder, directory, True)
            writable = for_writing(spot) if directory else folder
            st, path = known[name], q["Path"].rstrip("/") + "/" + name
            before = None
            if st:
                fd, now = open_file(writable, leaf, LARGE, True)
                require(unchanged(st, now), "changed")
                before = (fd, now)
            if before and now.st_size == length and scan(*before) == digest:
                for _ in take(stream, length):
                    pass
                versions.append(version(now, digest))
            else:
                nonce = sha((q["ID"] + "\0" + name).encode())[:32]
                versions.append(put(writable, leaf, path, before, take(stream, length), digest, nonce, recheck))
            if before:
                os.close(fd)
            if writable != folder:
                os.close(writable)
            os.close(spot)
            done += 1
        except Exception as error:
            if not sent:
                raise
            return dict(Error=code_of(error), Done=done, Failed=name)
    require(not stream.read(1), "changed")
    return dict(Parent=signature, Hash=q["Hash"], Size=q["Size"], Version=sha(repr(versions).encode()))


# ---- One request ----

def resolve(path):
    real = os.path.realpath(path)
    checked_path(real)
    try:
        st = os.stat(real)
    except FileNotFoundError:
        raise Refused("missing")
    return dict(Parent=sha(b""), Real=real, Folder=stat.S_ISDIR(st.st_mode))


def run(q, stream):
    global sent
    os.umask(0o077)
    require(sys.platform == "linux" and sys.version_info >= (3, 8), "unsupported")
    me = pwd.getpwuid(os.geteuid())
    require(q["User"] == me.pw_name and q["UID"] == str(os.geteuid()) and (q["User"] == "root") == root(), "path")
    home, op, commit, path = home_dir(), q["Op"], q["Commit"], q["Path"]
    reading = op in ("preview", "download", "copies", "resolve")
    require(reading and not commit or op in ("mkdir", "upload", "resume", "replace", "rollback", "batch"), "path")
    if op != "batch" or path != "/":
        checked_path(path)
    if op == "resolve":
        return resolve(path)
    if not reading and op != "batch":
        block = write_block(path, home)
        require(not block, block)
    if op in ("preview", "download", "copies", "replace", "rollback"):
        secret(path)
    parent, name = os.path.split(path) if op != "batch" else (path, "")
    place, signature = enter(parent)
    require(not q["Parent"] and not commit and not q["Deliver"] or q["Parent"] == signature, "changed")
    result = dict(Parent=signature)

    if op == "copies":
        fd, st = open_file(place, name, LARGE)
        return dict(result, Version=version(st, scan(fd, st)), Copies=copies(path))

    if reading:
        fd, st = open_file(place, name, TEXT if op == "preview" else LARGE)
        if op == "download" and q["Deliver"] and q.get("Stream"):
            require(version(st, q["Hash"]) == q["Version"] and st.st_size == q["Size"], "changed")
            require(scan(fd, st, sys.stdout.fileno()) == q["Hash"], "changed")
            return None
        digest = scan(fd, st)
        result.update(Version=version(st, digest), Hash=digest, Size=st.st_size)
        require(q["Version"] in ("", result["Version"]), "changed")
        if op == "preview" or q["Deliver"]:
            require(st.st_size <= SMALL, "large")
            os.lseek(fd, 0, os.SEEK_SET)
            with os.fdopen(fd, "rb") as source:
                data = source.read(st.st_size + 1)
            require(sha(data) == digest, "changed")
            if op == "preview":
                text_of(data)
                result["Locked"] = (write_block(path, home) or replaceable(st)
                                    or ("" if os.access(".", os.W_OK | os.X_OK, dir_fd=place) else "denied"))
            result["Body"] = base64.b64encode(data).decode()
        return result

    folder = for_writing(place)

    def recheck():
        again, now = enter(parent)
        os.close(again)
        require(now == signature, "changed")

    if op == "batch":
        return batch(q, stream, home, folder, signature, recheck)
    require(ID.fullmatch(q["ID"]), "path")
    if op == "mkdir":
        require(look(folder, name) is None, "exists")
        if commit:
            recheck()
            make_folder(folder, name, 0o700 if path == home + "/YamiVPS" else None)
            os.fsync(folder)
        return result

    editing = op in ("replace", "rollback")
    old = digest = None
    if editing or look(folder, name) is not None:
        fd, st = open_file(folder, name, TEXT if op == "replace" else LARGE, True)
        digest = scan(fd, st)
        old = (fd, st)
        result.update(Version=version(st, digest), Hash=digest, Size=st.st_size)
        require((not commit and not editing) or q["Version"] == result["Version"], "changed")
    else:
        require(not commit or not q["Version"], "changed")

    if op == "replace":
        os.lseek(fd, 0, os.SEEK_SET)
        original = os.read(fd, TEXT)
        text_of(original)
        if not commit:
            return dict(result, Body=base64.b64encode(original).decode())
        require(q["Size"] <= TEXT, "large")
        done = put(folder, name, path, old, take(stream, q["Size"]), q["Hash"], q["ID"], recheck,
                   check=lambda new: valid_edit(name, original, new))
        return dict(Parent=signature, Hash=q["Hash"], Size=q["Size"], Version=done)

    if op == "rollback":
        require(SLOT.fullmatch(q["Ref"]), "path")
        box = store(path)
        require(box is not None, "missing")
        source, meta = open_file(box, q["Ref"], LARGE)
        saved = scan(source, meta)
        if not commit:
            require(saved != digest, "same")
            result.update(Before=saved, Offset=meta.st_size)
            if max(st.st_size, meta.st_size) <= TEXT:
                os.lseek(fd, 0, os.SEEK_SET)
                os.lseek(source, 0, os.SEEK_SET)
                pair = os.read(fd, TEXT), os.read(source, TEXT)
                try:
                    text_of(pair[0]), text_of(pair[1])
                    result.update(Body=base64.b64encode(pair[0]).decode(), Backup=base64.b64encode(pair[1]).decode())
                except Refused:
                    pass  # shown by size and digest only
            return result
        require(saved == q["Hash"] and meta.st_size == q["Size"], "changed")
        os.lseek(source, 0, os.SEEK_SET)
        room(folder, meta.st_size)
        with os.fdopen(source, "rb") as data:
            done = put(folder, name, path, old, take(data, meta.st_size), saved, q["ID"], recheck)
        return dict(Parent=signature, Hash=saved, Size=meta.st_size, Version=done)

    # upload and resume
    require(0 <= q["Size"] <= LARGE, "large")
    part, offset = None, 0
    if op == "resume":
        temp = ".yv-part-" + q["ID"]
        part, meta = open_file(folder, temp, LARGE, True, os.O_RDWR)
        prefix = scan(part, meta)
        offset = meta.st_size
        result.update(Offset=offset, Prefix=prefix, Part=version(meta, prefix))
        require(not commit or q["Part"] == result["Part"] and q["Offset"] == offset <= q["Size"], "changed")
    room(folder, max(0, q["Size"] - offset))
    if not commit:
        return result
    if part is not None:
        os.lseek(part, offset, os.SEEK_SET)
    done = put(folder, name, path, old, take(stream, q["Size"] - offset), q["Hash"], q["ID"], recheck, part, True)
    return dict(Parent=signature, Hash=q["Hash"], Size=q["Size"], Version=done)


def code_of(error):
    if isinstance(error, Refused):
        return str(error)
    if isinstance(error, OSError):
        return {errno.EACCES: "denied", errno.EPERM: "denied", errno.ENOENT: "missing", errno.EEXIST: "exists",
                errno.EAGAIN: "busy", errno.ELOOP: "link", errno.ENOTDIR: "missing", errno.ENOSPC: "space",
                errno.EDQUOT: "quota", errno.EROFS: "readonly", errno.EIO: "sync"}.get(error.errno, "storage")
    return "path"


def main(handle):
    req = {}
    try:
        req = json.loads(sys.stdin.buffer.readline(16384))
        reply = handle(req, sys.stdin.buffer)
    except Exception as exc:
        reply = {"Error": "unknown" if sent else code_of(exc), "Partial": kept}
        if not sent:
            reply["NotCommitted"] = True
    if req.get("Stream") and req.get("Deliver"):
        sys.exit(0 if reply is None else 1)
    if req.get("Commit") is True:
        reply["Attempt"] = req.get("Attempt")
    print(json.dumps(reply, separators=(",", ":")))


if __name__ == "__main__":
    main(run)
