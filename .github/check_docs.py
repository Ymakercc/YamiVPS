"""Check local repository links and reject unexpected artifacts. Run from the root."""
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
