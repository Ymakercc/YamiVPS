"""Read-only, one fixed request per authenticated channel. No command input."""
import ipaddress
import json
import os
import pwd
import re
import selectors
import subprocess
import sys
import time

ATOM = re.compile(r"[a-zA-Z0-9_.:@+-]{1,64}")
NET = "/proc/net/"
NFT = ["/usr/sbin/nft", "-j", "-n", "list", "ruleset"]


class Refused(Exception):
    pass


def require(ok, reason="unsupported"):
    if not ok:
        raise Refused(reason)


def table(name, skip):
    remaining = 1048576
    with open(NET+name, "rb") as stream:
        for number in range(8193):
            raw = stream.readline(2049)
            if not raw:
                return
            remaining -= len(raw)
            require(remaining >= 0 and len(raw) <= 2048 and number < 8192, "limit")
            if number >= skip:
                yield raw.decode("ascii").strip()


def holders(rows):
    """Best effort. Never return arguments or follow the socket link."""
    wanted = {r["link"]: None for r in rows}
    if not wanted:
        return
    left = 16384
    deadline = time.monotonic()+1.5
    with os.scandir("/proc") as procs:
        for index, proc in enumerate(procs):
            if index >= 2304 or left <= 0 or time.monotonic() >= deadline:
                break
            if not proc.name.isdecimal():
                continue
            try:
                with os.scandir(proc.path+"/fd") as files:
                    for item in files:
                        if left <= 0 or time.monotonic() >= deadline:
                            break
                        left -= 1
                        try:
                            inode = os.readlink(item.path)
                        except OSError:
                            continue
                        if inode in wanted and wanted[inode] is None:
                            with open(proc.path+"/comm", "rb") as stream:
                                name = stream.read(64).rstrip(b"\n").decode("ascii", "replace")
                            if ATOM.fullmatch(name):
                                wanted[inode] = (int(proc.name), name)
            except OSError:
                continue
    for row in rows:
        owner = wanted[row.pop("link")]
        if owner:
            row["Pid"], row["Process"] = owner


def listeners():
    rows = []
    partial = False
    read = 0
    for name in ("tcp", "tcp6", "udp", "udp6"):
        tcp = name.startswith("tcp")
        try:
            for line in table(name, 1):
                fields = line.split()
                require(len(fields) >= 10)
                if fields[3] != ("0A" if tcp else "07"):
                    continue
                address, port = fields[1].split(":")
                require(len(address) == (32 if name.endswith("6") else 8) and len(port) == 4)
                packed = b"".join(int(address[i:i+8], 16).to_bytes(4, sys.byteorder)
                                  for i in range(0, len(address), 8))
                require(fields[9].isdecimal() and 0 < int(port, 16) <= 65535)
                if len(rows) >= 400:
                    partial = True
                    break
                inode = "socket:["+fields[9]+"]"
                rows.append(dict(Protocol="TCP" if tcp else "UDP", Address=str(ipaddress.ip_address(packed)),
                                 Port=int(port, 16), link=inode))
            read += 1
        except (OSError, Refused, ValueError):
            partial = True
    require(read or rows, "unavailable")
    try:
        holders(rows)
    except OSError:
        for item in rows:
            item.pop("link", None)
    return dict(Sockets=rows, Partial=partial)


def interfaces():
    rows = []
    partial = False
    for line in table("dev", 2):
        name, sep, counters = line.rpartition(":")
        fields = counters.split()
        if not sep or not ATOM.fullmatch(name) or len(fields) != 16 or not all(x.isdecimal() for x in fields):
            partial = True
            continue
        if len(rows) >= 128:
            partial = True
            break
        rows.append(dict(Name=name, Received=fields[0], Sent=fields[8], RxErrors=fields[2], TxErrors=fields[10]))
    return dict(Interfaces=rows, Partial=partial)


def ruleset():
    # Numeric JSON only. No shell, DNS lookups, elevation or fallback commands.
    deadline = time.monotonic()+5
    with subprocess.Popen(NFT, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                          cwd="/", env={"PATH": "/usr/bin:/bin", "LC_ALL": "C", "HOME": "/"}) as child:
        try:
            data = bytearray()
            with selectors.DefaultSelector() as sel:
                sel.register(child.stdout, selectors.EVENT_READ)
                while True:
                    delay = deadline-time.monotonic()
                    require(delay > 0 and sel.select(delay), "timeout")
                    block = os.read(child.stdout.fileno(), 32768)
                    if not block:
                        break
                    data.extend(block)
                    require(len(data) <= 1048576, "limit")
            require(child.wait(timeout=max(0.01, deadline-time.monotonic())) == 0, "unavailable")
            return json.loads(data)["nftables"]
        finally:
            if child.poll() is None:
                child.kill()


def firewall():
    entries = ruleset()
    require(isinstance(entries, list) and len(entries) <= 8192, "limit")
    chains = {}
    partial = False
    for entry in entries:
        if "chain" in entry:
            c = entry["chain"]
            key = (c["family"], c["table"], c["name"])
            if not all(ATOM.fullmatch(x) for x in key) or len(chains) >= 256:
                partial = True
                continue
            require(key not in chains)
            chains[key] = dict(Family=key[0], Table=key[1], Chain=key[2], Hook=c.get("hook", ""),
                               Policy=c.get("policy", ""), Rules=0, Accept=0, Drop=0, Reject=0)
    for entry in entries:
        if "rule" in entry:
            r = entry["rule"]
            chain = chains.get((r["family"], r["table"], r["chain"]))
            if not chain:
                partial = True
                continue
            chain["Rules"] += 1
            for verdict in ("accept", "drop", "reject"):
                if any(verdict in expr for expr in r["expr"]):
                    chain[verdict.title()] += 1
                    break
    # No addresses, matches, rule bodies, handles or comments returned.
    return dict(Chains=list(chains.values()), Partial=partial)


READERS = {"interfaces": interfaces, "listeners": listeners, "firewall": firewall}


def inspect(q):
    require(sys.platform == "linux" and sys.version_info >= (3, 8))
    require(q["Mode"] == "inspect" and q["Kind"] in READERS and
            q == dict(Kind=q["Kind"], Mode="inspect", User=q["User"], UID=q["UID"], Target="",
                      Action="", Binding="", Version="", Minutes=0))
    uid = os.geteuid()
    require(str(uid) == q["UID"] and pwd.getpwuid(uid).pw_name == q["User"]
            and (uid == 0) == (q["User"] == "root"), "identity")
    return dict(Snapshot=dict(Kind=q["Kind"], **READERS[q["Kind"]]()))


if __name__ == "__main__":
    try:
        reply = inspect(json.loads(sys.stdin.buffer.readline(4096)))
    except Exception as exc:
        reason = (str(exc) if isinstance(exc, Refused) else "missing" if isinstance(exc, FileNotFoundError)
                  else "denied" if isinstance(exc, PermissionError) else "timeout" if isinstance(exc, subprocess.TimeoutExpired)
                  else "unsupported")
        reply = dict(Error=reason)
    print(json.dumps(reply, separators=(",", ":")))
