"""Check local repository links and reject unexpected artifacts. Run from the root."""
import hashlib
import posixpath
import re
import subprocess
from pathlib import Path, PurePosixPath
from urllib.parse import unquote, urlsplit

tracked = subprocess.check_output(["git", "ls-files", "-z"]).decode().split("\0")
files = set(filter(None, tracked))
targets = files | {str(parent) for f in files for parent in PurePosixPath(f).parents}
blocked = re.compile(
    r"(?i)(?:^|/)(?:\.env[^/]*|\.ssh|\.npmrc|\.netrc|id_[^/]*|known_hosts[^/]*|"
    r"workspace|history|backups|node_modules|build|dist)(?:/|$)"
    r"|\.(?:exe|msi|msix|msixbundle|dll|pdb|zip|7z|tar\.gz|key|pem|pub|pfx|p12|ppk|"
    r"db(?:-wal|-shm|-journal)?|sqlite\d*|log|dmp|har|token|secret|bak)$"
)
errors = []
# Reviewed MPL text and upstream subcomponent notices. Review changes on upgrades.
expected = {
    "LICENSE": "3f3d9e0024b1921b067d6f7f88deb4a60cbe7a78e76c64e3f1d7fc3b779b9d04",
    "licenses/go-common-file-dialog-MIT.txt": "2c09e92358414ef4da9739026acadfbd0663118e590238b306d70ccf60db3159",
    "licenses/typescriptify-Apache-2.0.txt": "e4794d2db458f14f6bcbd2958b58729c91f274a27c08068e65d9e521d2bd941d",
    "licenses/webviewloader-ISC.txt": "e2c9290019954c3c3664428b73b34186b2bb8faad9b2c50605d7cdd9df5c7177",
    "licenses/winc-MIT.txt": "bccedbce38390429aa2fbb6cdff1e5622be8cd14c2b5b6b1f522db1813cdbb46",
}
for name, digest in expected.items():
    path = Path(name)
    if (name not in files or path.is_symlink() or not path.is_file()
            or hashlib.sha256(path.read_bytes()).hexdigest() != digest):
        errors.append(f"Missing or changed license text in {name}")
for name in ("NOTICE", "THIRD_PARTY_NOTICES.md", "BRANDING.md"):
    if name not in files:
        errors.append(f"Missing notice file {name}")
if "NOTICE" in files and "SPDX-License-Identifier: MPL-2.0" not in Path("NOTICE").read_text(encoding="utf-8"):
    errors.append("Missing MPL-2.0 designation in NOTICE")

links = 0
for name in sorted(files):
    path = Path(name)
    if blocked.search(name) or path.is_symlink():
        errors.append(f"Review tracked path {name}")
        continue
    if path.suffix.lower() != ".md":
        continue
    fenced = False
    for line_no, line in enumerate(path.read_text(encoding="utf-8-sig").splitlines(), 1):
        if line.lstrip().startswith(("```", "~~~")):
            fenced = not fenced
            continue
        if fenced:
            continue
        for raw in re.findall(r"\]\(([^)\s]+)", line):
            url = urlsplit(raw)
            if url.scheme or url.netloc or not url.path:
                continue
            target = posixpath.normpath(posixpath.join(posixpath.dirname(name), unquote(url.path)))
            links += 1
            if target not in targets:
                errors.append(f"{name} line {line_no} points to missing {target}")

print(f"Checked {len(files)} tracked paths and {links} local Markdown links")
if errors:
    raise SystemExit("\n".join(errors))
