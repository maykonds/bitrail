"""Bounded repository discovery and reproducible local skill publishing."""
from __future__ import annotations

import argparse
from collections import Counter, defaultdict
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile

SKIP = {".git", ".bitrail", ".agents", ".claude", ".codex", ".gemini", ".venv",
        "vendor", "node_modules", "build", "dist", "target", "__pycache__", "generated"}
MANIFESTS = {"go.mod", "pubspec.yaml", "package.json", "pyproject.toml", "Cargo.toml",
             "pom.xml", "build.gradle", "build.gradle.kts", "Makefile", "Gemfile",
             "composer.json", "requirements.txt", "AGENTS.md"}
TEST = re.compile(r"(^|[./_-])(tests?|specs?|__tests__)([./_-]|$)", re.I)
NAME = re.compile(r"br-local-[a-z0-9]+(?:-[a-z0-9]+)*")
ROOTS = (".agents/skills", ".claude/skills")
SOURCE = ".bitrail/specialists"


def git(root, *args):
    return subprocess.check_output(["git", "-C", str(root), *args], timeout=20).decode("utf-8", "replace")


def eligible(path):
    p = Path(path)
    return (bool(p.name) and not SKIP.intersection(p.parts)
            and not any(c in path for c in "\r\n")
            and not re.search(r"(^|/)(\.env|\.npmrc|credentials|secrets?|id_rsa)|\.(pem|key|p12|lock|png|jpg|exe|pdf|g\.dart|pb\.go)$", path, re.I))


def scan(root, focus=""):
    files = {p for p in git(root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").split("\0")
             if eligible(p) and focus.casefold() in p.casefold()}
    changes = Counter()
    if subprocess.run(["git", "-C", str(root), "rev-parse", "--verify", "--quiet", "HEAD"],
                      stdout=subprocess.DEVNULL).returncode == 0:
        changes.update(p for p in git(root, "log", "-80", "--no-renames", "--format=", "--name-only",
                                      "-z", "--").split("\0") if p in files)
    groups = defaultdict(list)
    for path in sorted(files, key=lambda p: (-changes[p], p)):
        groups[Path(path).parent.as_posix()].append(path)
    areas = []
    for folder, paths in groups.items():
        examples = [p for p in paths if not TEST.search(p)]
        areas.append(dict(folder=folder, count=len(paths), touches=sum(changes[p] for p in paths),
                          examples=examples[:3], tests=[p for p in paths if TEST.search(p)][:2]))
    areas.sort(key=lambda a: (-a["touches"], -a["count"], a["folder"]))
    return dict(files=len(files), folders=len(groups),
                entrypoints=sorted(p for p in files if Path(p).name in MANIFESTS or p.startswith(".github/workflows/"))[:20],
                areas=areas[:12])


def local(root, rel):
    if not isinstance(rel, str) or not rel or "\\" in rel or ":" in rel or any(
            part in {"", ".", ".."} or part.rstrip(" .") != part for part in rel.split("/")):
        raise ValueError(f"unsafe relative path: {rel!r}")
    path = root
    for part in rel.split("/"):
        path /= part
        if path.is_symlink() or getattr(path, "is_junction", lambda: False)() or path.resolve() != path:
            raise ValueError(f"linked path: {rel}")
    return path


def digest(data):
    return hashlib.sha256(data.replace(b"\r\n", b"\n")).hexdigest()


def render(root, name):
    if not NAME.fullmatch(name) or len(name) >= 64:
        raise ValueError(f"invalid specialist name: {name}")
    data = json.loads(local(root, f"{SOURCE}/{name}.json").read_text(encoding="utf-8-sig"))
    if not isinstance(data, dict) or set(data) != {"description", "evidence", "steps", "pitfalls", "verify"}:
        raise ValueError("expected description, evidence, steps, pitfalls, verify")
    desc = data["description"]
    if not isinstance(desc, str) or not 20 <= len(desc.strip()) <= 240 or any(c in desc for c in "<>\r\n"):
        raise ValueError("expected a specific single-line description")
    lines = ["---", f"name: {name}", "description: " + json.dumps(desc, ensure_ascii=False), "---"]
    hashes = []
    for key, title in (("evidence", "Referências"), ("steps", "Fluxo"), ("pitfalls", "Armadilhas"), ("verify", "Validação")):
        values = data[key]
        if not isinstance(values, list) or not values:
            raise ValueError(f"{key} must be a non-empty list")
        lines.extend(["", "## " + title])
        for value in values:
            if not isinstance(value, str) or not value.strip() or len(value.splitlines()) != 1 or value != value.strip() or len(value)>400:
                raise ValueError(f"invalid {key} item")
            if key == "evidence":
                path = local(root, value)
                if not eligible(value) or not path.is_file() or path.stat().st_size > 2_000_000:
                    raise ValueError(f"invalid evidence: {value}")
                hashes.append(digest(path.read_bytes()))
                value = f"'{value}'"
            lines.append("- " + value)
    if len(set(data["evidence"])) < 2:
        raise ValueError("cite implementation and a test or caller")
    body = "\n".join(lines) + "\n"
    if len(lines)>89 or len(body)>6000:
        raise ValueError(f"{name} exceeds skill budget")
    return body + f"<!-- br-specialize {digest(body.encode())} {digest(''.join(hashes).encode())} -->\n"


def owned(text):
    body, _, footer = text.removesuffix("\n").rpartition("\n")
    match = re.fullmatch(r"<!-- br-specialize ([a-f0-9]{64}) [a-f0-9]{64} -->", footer)
    return match and match[1] == digest((body + "\n").encode())


def sync(root, mode, name=None):
    folder = local(root, SOURCE)
    names = [name] if name else sorted(p.stem for p in folder.glob("*.json"))
    if not name and mode == "check":
        for base in ROOTS:
            for skill in local(root, base).glob("br-local-*"):
                if skill.name not in names:
                    raise ValueError(f"specialist without recipe: {skill.name}")
    if not names:
        print("no recipes in .bitrail/specialists")
        return 0
    pending = []
    for item in names:
        content = render(root, item)
        if mode == "preview":
            print(content, end="")
        for base in ROOTS:
            path = local(root, f"{base}/{item}/SKILL.md")
            if not path.exists() and path.parent.exists() and any(path.parent.iterdir()):
                raise ValueError(f"occupied skill folder: {path.parent.relative_to(root)}")
            if path.exists():
                old = path.read_text(encoding="utf-8")
                if old == content:
                    continue
                if not owned(old):
                    raise ValueError(f"manual changes protected: {path.relative_to(root)}")
                if old.splitlines()[:-1] == content.splitlines()[:-1] and mode == "publish":
                    raise ValueError(f"review evidence for {item} before refreshing with --reviewed")
            pending.append((path, content))
    for path, content in pending:
        print(("write" if mode in ("publish", "reviewed") else "missing or stale"), path.relative_to(root))
        if mode in ("publish", "reviewed"):
            path.parent.mkdir(parents=True, exist_ok=True)
            with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", newline="\n", dir=path.parent, delete=False) as tmp:
                tmp.write(content)
            try:
                Path(tmp.name).replace(path)
            finally:
                Path(tmp.name).unlink(missing_ok=True)
    if not pending:
        print("up to date:", ", ".join(names))
    return int(mode == "check" and bool(pending))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("scan", "preview", "publish", "check"))
    parser.add_argument("--repo", type=Path, default=Path.cwd())
    parser.add_argument("--focus", default="")
    parser.add_argument("--name")
    parser.add_argument("--reviewed", action="store_true")
    args = parser.parse_args()
    root = Path(git(args.repo, "rev-parse", "--show-toplevel").strip()).resolve()
    if args.mode == "scan":
        print(json.dumps(scan(root, args.focus), ensure_ascii=False))
        return 0
    mode = "reviewed" if args.mode == "publish" and args.reviewed else args.mode
    return sync(root, mode, args.name)


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    try:
        sys.exit(main())
    except (OSError, ValueError, subprocess.SubprocessError) as err:
        sys.exit(str(err))
