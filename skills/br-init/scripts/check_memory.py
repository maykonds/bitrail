#!/usr/bin/env python3
"""Deterministic line-budget and structure validator for BitRail repository memory (0 tokens)."""

from __future__ import annotations

import argparse
import re
import subprocess
import sys
from pathlib import Path

BUDGETS: list[tuple[str, int, bool]] = [
    ("AGENTS.md", 60, True),
    (".bitrail/context.md", 160, True),
    (".bitrail/rules.md", 120, True),
    (".bitrail/decisions.md", 150, False),
]
AREA_MAX_LINES = 100


def resolve_repo_root(raw: str | None) -> Path:
    base = Path(raw).resolve() if raw else Path.cwd().resolve()
    try:
        out = subprocess.check_output(
            ["git", "-C", str(base), "rev-parse", "--show-toplevel"],
            stderr=subprocess.DEVNULL,
            text=True,
        ).strip()
        if out:
            return Path(out).resolve()
    except Exception:
        pass
    return base


def count_lines(path: Path) -> tuple[int, str]:
    text = path.read_text(encoding="utf-8", errors="replace")
    if not text:
        return 0, ""
    return len(text.splitlines()), text


def check_area_file(path: Path) -> list[str]:
    issues: list[str] = []
    lines, text = count_lines(path)
    if lines > AREA_MAX_LINES:
        issues.append(f"exceeds line budget ({lines}/{AREA_MAX_LINES})")
    if not text.startswith("---"):
        issues.append("missing YAML frontmatter with `paths:`")
    else:
        parts = text.split("---", 2)
        if len(parts) < 3 or not re.search(r"(?m)^\s*paths\s*:", parts[1]):
            issues.append("frontmatter missing `paths:` field")
    if not re.search(r"(?mi)^##\s+(Armadilhas|Landmines)\b", text):
        issues.append("missing mandatory `## Armadilhas` (or `## Landmines`) section")
    return issues


def main() -> int:
    parser = argparse.ArgumentParser(description="Validate BitRail repository memory budgets.")
    parser.add_argument("--repo", default=None, help="Repository root path (defaults to current Git root).")
    parser.add_argument("--strict", action="store_true", help="Fail if required core memory files are missing.")
    args = parser.parse_args()

    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8", errors="replace")

    root = resolve_repo_root(args.repo)
    failures = 0

    print(f"# BitRail Memory Budget Check ({root})")
    for rel, limit, required in BUDGETS:
        fp = root / rel
        if not fp.is_file():
            status = "MISSING"
            if args.strict and required:
                failures += 1
                print(f"- [FAIL] {rel}: {status} (required <= {limit} lines)")
            else:
                print(f"- [SKIP] {rel}: not created yet (budget <= {limit} lines)")
            continue

        lines, _ = count_lines(fp)
        if lines > limit:
            failures += 1
            print(f"- [FAIL] {rel}: {lines}/{limit} lines (trim {lines - limit} lines)")
        else:
            print(f"- [OK]   {rel}: {lines}/{limit} lines")

    areas_dir = root / ".bitrail" / "areas"
    if areas_dir.is_dir():
        area_files = sorted(p for p in areas_dir.glob("*.md") if p.is_file())
        for af in area_files:
            rel = af.relative_to(root).as_posix()
            lines, _ = count_lines(af)
            issues = check_area_file(af)
            if issues:
                failures += 1
                print(f"- [FAIL] {rel}: {lines}/{AREA_MAX_LINES} lines — {'; '.join(issues)}")
            else:
                print(f"- [OK]   {rel}: {lines}/{AREA_MAX_LINES} lines")

    if failures > 0:
        print(f"\nResult: FAILED ({failures} violation(s)). Compact memory files before finishing.")
        return 1

    print("\nResult: PASSED (all memory files within budget).")
    return 0


if __name__ == "__main__":
    sys.exit(main())
