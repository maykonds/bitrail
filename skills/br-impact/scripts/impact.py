#!/usr/bin/env python3
"""Deterministic Git impact map for legacy & multi-module repositories (0 tokens)."""

from __future__ import annotations

import argparse
import fnmatch
import json
import re
import subprocess
import sys
from collections import Counter, defaultdict
from pathlib import Path

IGNORE_PREFIXES = (
    "vendor/",
    "node_modules/",
    "build/",
    "dist/",
    ".dart_tool/",
    ".git/",
    ".bitrail/",
    ".agents/",
    ".claude/",
)
NOISE_FILES = {
    "pubspec.lock",
    "package-lock.json",
    "pnpm-lock.yaml",
    "yarn.lock",
    "composer.lock",
    "go.sum",
    "Cargo.lock",
    "Podfile.lock",
    "android/local.properties",
    "ios/Flutter/Generated.xcconfig",
    "ios/Flutter/flutter_export_environment.sh",
}
GENERATED_SUFFIXES = (".g.dart", ".freezed.dart", ".mocks.dart", ".pb.go", ".min.js", ".min.css")

SYMBOL_RE = re.compile(
    r"^\s*(?:export\s+|public\s+|protected\s+|abstract\s+|final\s+|sealed\s+|async\s+|static\s+)*"
    r"(?:class|interface|mixin|extension|enum|struct|type|func|function|def)\s+"
    r"(?:\([^)]*\)\s*)?([A-Za-z_][A-Za-z0-9_]{2,})"
)
STOP_SYMBOLS = {
    "main",
    "init",
    "test",
    "build",
    "state",
    "widget",
    "dispose",
    "toString",
    "fromJson",
    "toJson",
    "copyWith",
}


def run_git(repo: Path, args: list[str], timeout: float = 4.0) -> str:
    try:
        res = subprocess.run(
            ["git", "-C", str(repo), *args],
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=timeout,
            check=False,
        )
        return res.stdout if res.returncode == 0 else ""
    except Exception:
        return ""


def resolve_repo(raw: str | None) -> Path:
    base = Path(raw).resolve() if raw else Path.cwd().resolve()
    out = run_git(base, ["rev-parse", "--show-toplevel"]).strip()
    return Path(out).resolve() if out else base


def is_ignored(rel: str) -> bool:
    norm = rel.replace("\\", "/").lstrip("./")
    if not norm or norm in NOISE_FILES:
        return True
    if any(norm.startswith(p) for p in IGNORE_PREFIXES):
        return True
    if any(norm.endswith(s) for s in GENERATED_SUFFIXES):
        return True
    return False


def is_test_file(rel: str) -> bool:
    norm = rel.lower().replace("\\", "/")
    name = Path(norm).name
    return (
        norm.startswith("test/")
        or norm.startswith("tests/")
        or "/test/" in norm
        or "/tests/" in norm
        or "/__tests__/" in norm
        or "_test." in name
        or ".test." in name
        or ".spec." in name
        or name.endswith("test.php")
        or name.endswith("test.java")
        or name.endswith("test.kt")
    )


def collect_diff_seeds(repo: Path) -> list[str]:
    seeds: set[str] = set()
    for cmd in (["diff", "--name-only", "HEAD"], ["diff", "--name-only", "--cached"], ["ls-files", "--others", "--exclude-standard"]):
        for line in run_git(repo, cmd).splitlines():
            p = line.strip().replace("\\", "/")
            if p and not is_ignored(p):
                seeds.add(p)
    return sorted(seeds)


def resolve_seed_files(repo: Path, raw_seeds: list[str], all_files: list[str]) -> list[str]:
    if not raw_seeds:
        return collect_diff_seeds(repo)
    matched: set[str] = set()
    for s in raw_seeds:
        norm = s.replace("\\", "/").lstrip("./")
        if any(ch in norm for ch in "*?["):
            for f in all_files:
                if fnmatch.fnmatch(f, norm):
                    matched.add(f)
        else:
            candidate = (repo / norm)
            if candidate.is_file():
                matched.add(norm)
            else:
                for f in all_files:
                    if f == norm or f.endswith("/" + norm) or norm in f:
                        matched.add(f)
    return sorted(f for f in matched if not is_ignored(f))[:15]


def extract_symbols(repo: Path, seeds: list[str], explicit_symbols: list[str]) -> list[str]:
    syms: list[str] = []
    seen: set[str] = set()
    for s in explicit_symbols:
        s = s.strip()
        if s and s not in seen:
            seen.add(s)
            syms.append(s)
    for rel in seeds[:6]:
        fp = repo / rel
        if not fp.is_file() or is_test_file(rel):
            continue
        try:
            for line in fp.read_text(encoding="utf-8", errors="replace").splitlines()[:600]:
                m = SYMBOL_RE.match(line)
                if m:
                    sym = m.group(1)
                    if sym not in STOP_SYMBOLS and sym not in seen and not sym.startswith("_"):
                        seen.add(sym)
                        syms.append(sym)
                        if len(syms) >= 8:
                            return syms
        except Exception:
            continue
    return syms[:8]


def compute_cochange_and_hotspots(
    repo: Path, seeds: list[str], existing_files: set[str], max_commits: int, max_commit_files: int = 50
) -> tuple[list[dict], list[dict]]:
    if not seeds:
        return [], []
    seed_set = set(seeds)
    raw_log = run_git(repo, ["log", f"-n{max_commits}", "--name-only", "--pretty=format:__COMMIT__"], timeout=5.0)
    seed_commits: Counter[str] = Counter()
    pair_counts: dict[str, Counter[str]] = defaultdict(Counter)

    for block in raw_log.split("__COMMIT__"):
        files = [
            ln.strip().replace("\\", "/")
            for ln in block.splitlines()
            if ln.strip() and not is_ignored(ln.strip())
        ]
        unique = set(files)
        if not unique or len(unique) > max_commit_files:
            continue
        touched_seeds = unique & seed_set
        if not touched_seeds:
            continue
        for s in touched_seeds:
            seed_commits[s] += 1
            for other in unique:
                if other not in seed_set and (not existing_files or other in existing_files or (repo / other).is_file()):
                    pair_counts[s][other] += 1

    cochanges: list[dict] = []
    for s, partners in pair_counts.items():
        base = seed_commits[s]
        if base < 2:
            continue
        for partner, sup in partners.most_common(8):
            conf = sup / base
            if sup >= 2 and conf >= 0.25:
                cochanges.append(
                    {
                        "seed": s,
                        "partner": partner,
                        "support": sup,
                        "seed_commits": base,
                        "confidence": round(conf, 2),
                    }
                )
    cochanges.sort(key=lambda x: (x["confidence"], x["support"]), reverse=True)

    # 90-day hotspots across seeds + top co-change partners
    candidate_pool = seed_set | {c["partner"] for c in cochanges[:10]}
    recent_raw = run_git(repo, ["log", "--since=90 days ago", "--name-only", "--pretty=format:"], timeout=4.0)
    churn: Counter[str] = Counter()
    for ln in recent_raw.splitlines():
        p = ln.strip().replace("\\", "/")
        if p in candidate_pool:
            churn[p] += 1
    hotspots = [{"path": p, "commits_90d": n} for p, n in churn.most_common(6) if n >= 2]
    return cochanges[:10], hotspots


def find_external_callers(repo: Path, seeds: list[str], symbols: list[str]) -> list[dict]:
    seed_set = set(seeds)
    callers: list[dict] = []
    for sym in symbols[:6]:
        out = run_git(repo, ["grep", "-n", "-I", "-w", sym], timeout=3.0)
        count_for_sym = 0
        for ln in out.splitlines():
            parts = ln.split(":", 2)
            if len(parts) < 3:
                continue
            rel, line_no, snippet = parts[0].replace("\\", "/"), parts[1], parts[2].strip()
            if rel in seed_set or is_ignored(rel) or is_test_file(rel):
                continue
            callers.append(
                {
                    "symbol": sym,
                    "path": rel,
                    "line": int(line_no) if line_no.isdigit() else 0,
                    "snippet": snippet[:110],
                }
            )
            count_for_sym += 1
            if count_for_sym >= 8 or len(callers) >= 30:
                break
        if len(callers) >= 30:
            break
    return callers


def check_test_coverage(seeds: list[str], all_files: list[str]) -> list[dict]:
    test_files = [f for f in all_files if is_test_file(f)]
    results: list[dict] = []
    for s in seeds:
        if is_test_file(s):
            continue
        stem = Path(s).stem.lower()
        matches = [
            tf
            for tf in test_files
            if Path(tf).name.lower().startswith(stem + "_test.")
            or Path(tf).name.lower().startswith(stem + ".test.")
            or Path(tf).name.lower().startswith(stem + ".spec.")
            or Path(tf).stem.lower() == stem + "test"
        ]
        results.append({"path": s, "covered": bool(matches), "tests": matches[:3]})
    return results


def match_memory_areas(repo: Path, relevant_paths: list[str]) -> list[dict]:
    areas_dir = repo / ".bitrail" / "areas"
    if not areas_dir.is_dir() or not relevant_paths:
        return []
    matched: list[dict] = []
    for af in sorted(areas_dir.glob("*.md")):
        text = af.read_text(encoding="utf-8", errors="replace")
        globs: list[str] = []
        if text.startswith("---"):
            parts = text.split("---", 2)
            if len(parts) >= 3:
                for m in re.finditer(r"""['"]?([A-Za-z0-9_./*\-\[\]]+)['"]?""", parts[1]):
                    tok = m.group(1)
                    if tok not in ("paths",) and ("/" in tok or "*" in tok):
                        globs.append(tok)
        hits = [
            p
            for p in relevant_paths
            if any(fnmatch.fnmatch(p, g) or (g.endswith("/**") and p.startswith(g[:-3] + "/")) for g in globs)
        ]
        if hits:
            matched.append({"area": af.relative_to(repo).as_posix(), "matched_files": hits[:5]})
    return matched


def render_markdown(report: dict) -> str:
    lines = [f"# BitRail Legacy Impact Map (`{report['repo']}`)"]
    seeds = report["seeds"]
    if not seeds and not report["symbols"]:
        lines.append("\nNo target files or git diff changes found. Pass `<file_or_glob>` or `--symbol <Name>`.")
        return "\n".join(lines)

    if seeds:
        lines.append("\n## Target Seeds")
        for s in seeds:
            lines.append(f"- `{s}`")

    if report["areas"]:
        lines.append("\n## Activated Area Memory (READ THESE BEFORE EDITING)")
        for a in report["areas"]:
            lines.append(f"- `{a['area']}` (matches: {', '.join(f'`{m}`' for m in a['matched_files'])})")

    if report["co_change"]:
        lines.append("\n## Hidden Coupling (Historical Co-Change)")
        for c in report["co_change"]:
            pct = int(c["confidence"] * 100)
            lines.append(
                f"- `{c['partner']}` changes with `{c['seed']}` in **{pct}%** of commits ({c['support']}/{c['seed_commits']})"
            )

    if report["callers"]:
        lines.append("\n## External Callers (`git grep`)")
        for cal in report["callers"]:
            lines.append(f"- `{cal['symbol']}` -> `{cal['path']}:{cal['line']}`: `{cal['snippet']}`")

    if report["coverage"]:
        lines.append("\n## Test Coverage Signal")
        for cov in report["coverage"]:
            if cov["covered"]:
                tlist = ", ".join(f"`{t}`" for t in cov["tests"])
                lines.append(f"- [COVERED] `{cov['path']}` -> {tlist}")
            else:
                lines.append(f"- [UNCOVERED] `{cov['path']}` (no direct unit test file detected)")

    if report["hotspots"]:
        lines.append("\n## 90-Day Churn Hotspots")
        for h in report["hotspots"]:
            lines.append(f"- `{h['path']}` ({h['commits_90d']} commits in last 90d)")

    return "\n".join(lines)


def main() -> int:
    parser = argparse.ArgumentParser(description="Compute deterministic Git impact map (0 tokens).")
    parser.add_argument("seeds", nargs="*", help="Seed file paths or globs (defaults to current git diff if omitted).")
    parser.add_argument("--symbol", action="append", default=[], help="Explicit symbol name to trace callers for.")
    parser.add_argument("--repo", default=None, help="Repository root path.")
    parser.add_argument("--commits", type=int, default=500, help="Commit history depth for co-change analysis.")
    parser.add_argument("--json", action="store_true", help="Emit JSON instead of Markdown.")
    args = parser.parse_args()

    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8", errors="replace")

    repo = resolve_repo(args.repo)
    all_files = [
        ln.strip().replace("\\", "/")
        for ln in run_git(repo, ["ls-files"], timeout=4.0).splitlines()
        if ln.strip() and not is_ignored(ln.strip())
    ]
    seeds = resolve_seed_files(repo, args.seeds, all_files)
    symbols = extract_symbols(repo, seeds, args.symbol)
    cochange, hotspots = compute_cochange_and_hotspots(repo, seeds, set(all_files), args.commits)
    callers = find_external_callers(repo, seeds, symbols)
    coverage = check_test_coverage(seeds, all_files)
    relevant = sorted(set(seeds) | {c["partner"] for c in cochange} | {c["path"] for c in callers})
    areas = match_memory_areas(repo, relevant)

    report = {
        "repo": repo.name,
        "seeds": seeds,
        "symbols": symbols,
        "areas": areas,
        "co_change": cochange,
        "callers": callers,
        "coverage": coverage,
        "hotspots": hotspots,
    }
    if args.json:
        print(json.dumps(report, indent=2, ensure_ascii=False))
    else:
        print(render_markdown(report))
    return 0


if __name__ == "__main__":
    sys.exit(main())
