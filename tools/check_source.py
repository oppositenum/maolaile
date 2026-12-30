"""Check a clean source-only tree locally. No live environment or credentials."""
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
FILES = [
    ".gitignore", "README.md", "ARCHITECTURE.md", "OTHER_AUDIT.md", "MIGRATION.md",
    "go.mod", "go.sum", "schema.sql", "config.example.json",
    "web/index.html", "web/console.js", "web/console.css",
]
PATTERNS = ("cmd/**/*.go", "internal/**/*.go", "migrations/*.sql", "tools/*.py")
PRIVATE = re.compile(r"/(?:Users|Volumes)/[^\s]+|[?&]token=[A-Za-z0-9_-]{12,}|-----BEGIN [A-Z ]*PRIVATE KEY-----")
CHECKS = (
    ["go", "test", "./..."], ["go", "vet", "./..."],
    ["node", "--check", "web/console.js"], ["python3", "tools/check_routes.py"],
)


def main():
    env = {k: v for k, v in os.environ.items() if not k.startswith("MAOLAILE_")}
    env.update(GOWORK="off", GOPROXY="off", GOTOOLCHAIN="local", PYTHONDONTWRITEBYTECODE="1")
    paths = {ROOT / name for name in FILES}
    for pattern in PATTERNS:
        paths.update(ROOT.glob(pattern))
    with tempfile.TemporaryDirectory(prefix="source-check-") as tmp:
        for src in sorted(paths):
            rel = src.relative_to(ROOT)
            if src.resolve() != src or not src.is_file():
                raise SystemExit(f"Unexpected source path: {rel}")
            if PRIVATE.search(src.read_text(encoding="utf-8")):
                raise SystemExit(f"Review private data in {rel}")
            dst = Path(tmp) / rel
            dst.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(src, dst)
        if json.loads((Path(tmp) / "config.example.json").read_text())["mysql_dsn"]:
            raise SystemExit("Leave mysql_dsn empty in the example")
        for cmd in CHECKS:
            subprocess.run(cmd, cwd=tmp, env=env, check=True)
    print(f"Checked {len(paths)} source files without the local config or data directory.")


if __name__ == "__main__":
    main()
