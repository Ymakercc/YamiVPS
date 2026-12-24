"""Opt-in WSL loopback fixture. Never execute a command received via SSH."""
import base64
import json
import os
from pathlib import Path
import pwd
import subprocess
import sys
import tempfile

scripts = Path(__file__).resolve().parents[1] / "cmd/yamivps/scripts"
account = pwd.getpwuid(os.geteuid())
assert os.geteuid() != 0
with tempfile.TemporaryDirectory(prefix="yv-wire-", dir=account.pw_dir) as home:
    prefix = """import pwd, os
real = pwd.getpwuid(os.geteuid())
pwd.getpwuid = lambda uid: pwd.struct_passwd((*real[:5], %r, real.pw_shell))
""" % home
    for line in sys.stdin.buffer:
        header, body = base64.b64decode(line).split(b"\n", 1)
        req = json.loads(header)
        assert (req["User"], req["UID"]) == ("viewer", "1001")
        assert req["Path"].startswith("/home/viewer/YamiVPS")
        req.update(Path=home + req["Path"][len("/home/viewer"):],
                   UID=str(os.geteuid()), User=account.pw_name)
        if req.get("Destination"):
            assert req["Destination"].startswith("/home/viewer/YamiVPS/")
            req["Destination"] = home + req["Destination"][len("/home/viewer"):]
        data = json.dumps(req).encode() + b"\n" + body
        proc = subprocess.run([sys.executable, "-I", "-S", "-B", "-c",
                               prefix + (scripts / ("host_files.py" if req.get("Wide") else "managed_files.py")).read_text(encoding="utf-8")],
                              input=data, stdout=subprocess.PIPE, check=True, timeout=10)
        if req.get("Stream") and req.get("Deliver"):
            print(base64.b64encode(proc.stdout).decode(), flush=True)
        else:
            print(proc.stdout.decode().strip(), flush=True)
