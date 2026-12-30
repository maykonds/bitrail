#!/usr/bin/env python3
"""BitRail v2.2 Passthrough Launcher (`br`): Cockpit TUI, @project resolver, dual-model router & token auditor."""

from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import sys
import time
from pathlib import Path
from typing import Any

THIS_DIR = Path(__file__).resolve().parent
if str(THIS_DIR) not in sys.path:
    sys.path.insert(0, str(THIS_DIR))

from telemetry import (  # noqa: E402
    capture_pre_launch_snapshot,
    collect_session_audit,
    format_audit_receipt,
    ledger_path,
    load_ledger,
    remove_demand_record,
    render_stats_report,
    upsert_demand_record,
)
from tui import LaunchAction, run_cockpit_tui  # noqa: E402

SUPPORTED_AGENTS = ("claude", "agy", "codex")

SKIP_SCAN_DIRS = {
    ".git",
    "node_modules",
    "vendor",
    "build",
    "dist",
    "target",
    ".dart_tool",
    ".gradle",
    ".idea",
    ".vscode",
    ".venv",
    "venv",
    "__pycache__",
    ".bitrail",
    ".agents",
    ".claude",
}

DEFAULT_AGENT_PROFILES: dict[str, dict[str, str]] = {
    "claude": {
        "fast_model": "sonnet",
        "fast_effort": "medium",
        "strong_model": "opus",
        "strong_effort": "high",
        "hybrid_plan_model": "opusplan",
    },
    "agy": {
        "fast_model": "gemini-4-carbon-medium",
        "fast_effort": "medium",
        "strong_model": "gemini-4-neon-high",
        "strong_effort": "high",
        "subagent_strong_tier": "pro",
    },
    "codex": {
        "fast_model": "gpt-6.2-sol",
        "fast_effort": "medium",
        "strong_model": "gpt-6.2-sol",
        "strong_effort": "high",
    },
}


def config_path() -> Path:
    override = os.environ.get("BITRAIL_CONFIG")
    if override:
        return Path(override).expanduser().resolve()
    xdg = os.environ.get("XDG_CONFIG_HOME")
    base = Path(xdg).expanduser() if xdg else (Path.home() / ".config")
    return base / "bitrail" / "config.json"


def detect_default_agent() -> str:
    for name in SUPPORTED_AGENTS:
        if shutil.which(name):
            return name
    return "claude"


def default_config() -> dict[str, Any]:
    return {
        "schema_version": 2,
        "default_agent": detect_default_agent(),
        "stay_in_tui": True,
        "scan_roots": [],
        "projects": {},
        "agents": json.loads(json.dumps(DEFAULT_AGENT_PROFILES)),
    }


def load_config() -> dict[str, Any]:
    cfg = default_config()
    p = config_path()
    if not p.is_file():
        return cfg
    try:
        raw = json.loads(p.read_text(encoding="utf-8"))
        if isinstance(raw.get("default_agent"), str) and raw["default_agent"] in SUPPORTED_AGENTS:
            cfg["default_agent"] = raw["default_agent"]
        if isinstance(raw.get("stay_in_tui"), bool):
            cfg["stay_in_tui"] = raw["stay_in_tui"]
        if isinstance(raw.get("scan_roots"), list):
            cfg["scan_roots"] = [str(x) for x in raw["scan_roots"]]
        if isinstance(raw.get("pricing"), dict):
            cfg["pricing"] = raw["pricing"]
        if isinstance(raw.get("projects"), dict):
            cfg["projects"] = {str(k): str(v) for k, v in raw["projects"].items()}
        if isinstance(raw.get("agents"), dict):
            for ag in SUPPORTED_AGENTS:
                if isinstance(raw["agents"].get(ag), dict):
                    for k, v in raw["agents"][ag].items():
                        if isinstance(v, str) and v.strip():
                            cfg["agents"][ag][k] = v.strip()
    except Exception as exc:
        print(f"[br] Warning: failed to parse {p} ({exc}); using defaults.", file=sys.stderr)
    return cfg


def save_config(cfg: dict[str, Any]) -> None:
    p = config_path()
    p.parent.mkdir(parents=True, exist_ok=True)
    tmp = p.with_suffix(".json.tmp")
    tmp.write_text(json.dumps(cfg, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    os.replace(tmp, p)


def normalize_alias(name: str) -> str:
    clean = name.strip().lstrip("@").lower()
    clean = re.sub(r"[^a-z0-9_-]+", "-", clean).strip("-")
    return clean or "repo"


def canonical_key(name: str) -> str:
    return re.sub(r"[-_]+", "-", name.strip().lstrip("@").lower())


def resolve_project_alias(token: str, projects: dict[str, str]) -> tuple[str, str] | None:
    raw = token.strip().lstrip("@")
    if not raw:
        return None
    if raw in projects:
        return raw, projects[raw]
    lower_map = {k.lower(): k for k in projects}
    if raw.lower() in lower_map:
        k = lower_map[raw.lower()]
        return k, projects[k]
    canon = canonical_key(raw)
    for k, v in projects.items():
        if canonical_key(k) == canon:
            return k, v
    if token.startswith("@"):
        matches = [k for k in projects if canonical_key(k).startswith(canon)]
        if len(matches) == 1:
            return matches[0], projects[matches[0]]
    return None


def scan_repositories(roots: list[Path], max_depth: int = 3) -> dict[str, str]:
    found: list[Path] = []

    def walk(curr: Path, depth: int) -> None:
        if depth > max_depth:
            return
        try:
            entries = sorted(curr.iterdir(), key=lambda x: x.name.lower())
        except Exception:
            return
        if any(e.name == ".git" for e in entries):
            found.append(curr.resolve())
            return
        for e in entries:
            if e.is_dir() and not e.is_symlink() and e.name not in SKIP_SCAN_DIRS and not e.name.startswith("."):
                walk(e, depth + 1)

    for r in roots:
        if r.is_dir():
            walk(r.resolve(), 0)

    discovered: dict[str, str] = {}
    collisions: dict[str, Path] = {}
    for repo in found:
        alias = normalize_alias(repo.name)
        if alias in discovered and discovered[alias] != str(repo):
            prev = collisions.get(alias)
            if prev:
                del discovered[alias]
                prev_alias = normalize_alias(f"{prev.parent.name}-{prev.name}")
                discovered[prev_alias] = str(prev)
            alias = normalize_alias(f"{repo.parent.name}-{repo.name}")
        discovered[alias] = str(repo)
        collisions[alias] = repo
    return discovered


def sync_claude_subagent_models(strong_model: str) -> list[str]:
    updated: list[str] = []
    agents_dir = Path.home() / ".claude" / "agents"
    for fname in ("bitrail-architect.md", "bitrail-critic.md"):
        fp = agents_dir / fname
        if fp.is_file():
            txt = fp.read_text(encoding="utf-8")
            new_txt, n = re.subn(r"(?m)^model:\s*.*$", f"model: {strong_model}", txt, count=1)
            if n > 0 and new_txt != txt:
                fp.write_text(new_txt, encoding="utf-8")
                updated.append(str(fp))
    return updated


def build_agent_command(
    cfg: dict[str, Any],
    agent: str,
    tier: str,
    cwd: Path,
    extra_dirs: list[Path],
    prompt: str,
    continue_session: bool = False,
    use_worktree: bool = False,
    session_id: str | None = None,
    resume_session_id: str | None = None,
) -> list[str]:
    prof = cfg["agents"][agent]
    exe = shutil.which(agent) or agent
    is_plan = tier == "plan"

    if agent == "claude":
        cmd = [exe]
        if resume_session_id:
            cmd.extend(["--resume", resume_session_id])
        elif continue_session:
            cmd.append("--continue")
        elif session_id:
            cmd.extend(["--session-id", session_id])
        if use_worktree:
            cmd.append("--worktree")
        if is_plan:
            model = prof.get("hybrid_plan_model") or prof["strong_model"]
            cmd.extend(["--model", model, "--effort", prof["strong_effort"], "--permission-mode", "plan"])
        else:
            cmd.extend(["--model", prof["fast_model"], "--effort", prof["fast_effort"]])
        for d in extra_dirs:
            cmd.extend(["--add-dir", str(d)])
        if prompt:
            cmd.append(prompt)
        return cmd

    if agent == "agy":
        cmd = [exe]
        if resume_session_id:
            cmd.extend(["--conversation", resume_session_id])
        elif continue_session:
            cmd.append("--continue")
        if is_plan:
            cmd.extend(["--mode", "plan", "--model", prof["strong_model"], "--effort", prof["strong_effort"]])
        else:
            cmd.extend(["--model", prof["fast_model"], "--effort", prof["fast_effort"]])
        for d in extra_dirs:
            cmd.extend(["--add-dir", str(d)])
        if prompt:
            cmd.extend(["-i", prompt])
        return cmd

    if agent == "codex":
        if resume_session_id:
            cmd = [exe, "resume", resume_session_id, "-C", str(cwd)]
            for d in extra_dirs:
                cmd.extend(["--add-dir", str(d)])
            return cmd
        if continue_session and not prompt:
            cmd = [exe, "resume", "--last", "-C", str(cwd)]
            for d in extra_dirs:
                cmd.extend(["--add-dir", str(d)])
            return cmd
        cmd = [exe, "-C", str(cwd)]
        if use_worktree:
            cmd.append("--worktree")
        model = prof["strong_model"] if is_plan else prof["fast_model"]
        effort = prof["strong_effort"] if is_plan else prof["fast_effort"]
        cmd.extend(["-m", model, "-c", f'model_reasoning_effort="{effort}"'])
        for d in extra_dirs:
            cmd.extend(["--add-dir", str(d)])
        if prompt:
            cmd.append(prompt)
        return cmd

    raise ValueError(f"Unsupported agent: {agent}")


def launch_session_with_audit(
    cfg: dict[str, Any],
    agent: str,
    tier: str,
    primary_alias: str | None,
    cwd: Path,
    extra_projects: list[tuple[str, Path]],
    prompt: str,
    continue_session: bool = False,
    use_worktree: bool = False,
    dry_run: bool = False,
    resume_session_id: str | None = None,
    resume_demand_id: str | None = None,
    print_receipt: bool = True,
) -> tuple[int, str]:
    if not cwd.is_dir():
        msg = f"[br] Error: target directory does not exist: {cwd}"
        print(msg, file=sys.stderr)
        return 1, msg

    snap = capture_pre_launch_snapshot(
        agent=agent,
        cwd=cwd,
        existing_session_id=resume_session_id,
        continue_flag=continue_session,
    )

    extra_dirs = [p for _, p in extra_projects]
    assigned_sid = snap.get("session_id") if (agent == "claude" and not resume_session_id and not continue_session) else None
    cmd = build_agent_command(
        cfg=cfg,
        agent=agent,
        tier=tier,
        cwd=cwd,
        extra_dirs=extra_dirs,
        prompt=prompt,
        continue_session=continue_session,
        use_worktree=use_worktree,
        session_id=assigned_sid,
        resume_session_id=resume_session_id,
    )

    prof = cfg["agents"][agent]
    tier_label = (
        f"PLAN/STRONG ({prof.get('hybrid_plan_model') or prof['strong_model']} | effort={prof['strong_effort']})"
        if tier == "plan"
        else f"FAST/EXECUTOR ({prof['fast_model']} | effort={prof['fast_effort']} -> subagents: {prof.get('subagent_strong_tier') or prof['strong_model']})"
    )

    if dry_run:
        payload = {
            "agent": agent,
            "tier": tier,
            "tier_summary": tier_label,
            "primary_project": primary_alias or cwd.name,
            "cwd": str(cwd),
            "extra_dirs": [str(d) for d in extra_dirs],
            "prompt": prompt,
            "session_id": assigned_sid or resume_session_id or "",
            "argv": cmd,
        }
        print(json.dumps(payload, indent=2, ensure_ascii=False))
        return 0, ""

    if not shutil.which(agent):
        msg = f"[br] Error: CLI '{agent}' not found in PATH."
        print(msg, file=sys.stderr)
        return 1, msg

    proj_names = ([primary_alias] if primary_alias else []) + [a for a, _ in extra_projects]
    proj_banner = " + ".join(f"@{p}" for p in proj_names) if proj_names else str(cwd)
    action_tag = "RESUMING" if resume_session_id else "LAUNCHING"
    print(f"[br] {action_tag} {proj_banner}  |  agent={agent}  |  mode={tier_label}")

    rc = 0
    try:
        completed = subprocess.run(cmd, cwd=str(cwd))
        rc = completed.returncode
    except KeyboardInterrupt:
        rc = 130

    ended_at = time.time()
    audit = collect_session_audit(snap, ended_at=ended_at, custom_pricing=cfg.get("pricing"))
    has_activity = int(audit.get("user_turns", 0)) > 0 or int(audit.get("totals", {}).get("total_tokens", 0)) > 0

    receipt = ""
    if has_activity:
        lpath = ledger_path(config_path())
        rec = upsert_demand_record(
            lpath=lpath,
            agent=agent,
            tier=tier,
            projects=proj_names,
            cwd=str(cwd),
            initial_prompt=prompt,
            audit=audit,
            resume_demand_id=resume_demand_id,
        )
        receipt = format_audit_receipt(rec)
        if print_receipt:
            print(receipt)
    return rc, receipt


def launch_cockpit() -> int:
    lpath = ledger_path(config_path())

    def _load() -> tuple[dict[str, Any], list[dict[str, Any]]]:
        return load_config(), load_ledger(lpath)

    def _on_action(act: LaunchAction, cur_cfg: dict[str, Any]) -> str:
        if act.kind == "scan":
            roots_cfg = [Path(r) for r in cur_cfg.get("scan_roots", []) if Path(r).is_dir()]
            if not roots_cfg:
                # Infer common parent from registered projects or use cwd
                parents = {Path(v).parent for v in cur_cfg.get("projects", {}).values() if Path(v).exists()}
                roots_cfg = sorted(parents)[:3] if parents else [Path.cwd()]
            discovered = scan_repositories(roots_cfg)
            cur_cfg.setdefault("projects", {}).update(discovered)
            save_config(cur_cfg)
            return f"Scanned & updated {len(discovered)} project(s)."

        if act.kind == "delete" and act.demand_record:
            removed = remove_demand_record(lpath, str(act.demand_record.get("demand_id", "")))
            return "Demanda removida do ledger." if removed else "Demanda não encontrada no ledger."

        if act.kind == "resume" and act.demand_record:
            rec = act.demand_record
            primary_alias = act.projects[0][0] if act.projects else None
            primary_cwd = act.projects[0][1] if act.projects else Path(rec.get("cwd", "."))
            extras = act.projects[1:] if len(act.projects) > 1 else []
            _, receipt = launch_session_with_audit(
                cfg=cur_cfg,
                agent=act.agent,
                tier=act.tier,
                primary_alias=primary_alias,
                cwd=primary_cwd,
                extra_projects=extras,
                prompt="",
                resume_session_id=str(rec.get("native_session_id", "")),
                resume_demand_id=str(rec.get("demand_id", "")),
                print_receipt=False,
            )
            return receipt or "Resumed session closed (no new token delta detected)."

        if act.kind == "launch" and act.projects:
            primary_alias, primary_cwd = act.projects[0]
            _, receipt = launch_session_with_audit(
                cfg=cur_cfg,
                agent=act.agent,
                tier=act.tier,
                primary_alias=primary_alias,
                cwd=primary_cwd,
                extra_projects=act.projects[1:],
                prompt=act.prompt,
                print_receipt=False,
            )
            return receipt or "Session ended (0 turns recorded)."
        return ""

    return run_cockpit_tui(load_state_fn=_load, save_cfg_fn=save_config, on_action_fn=_on_action)


def print_help() -> None:
    print(
        """BitRail Cockpit & Launcher (`br`) — TUI cockpit, @project launcher, dual-model router & token auditor

Usage:
  br  (or `br tui`)                        Open the ultra-lightweight BitRail Cockpit TUI
  br @<project> [@<proj2>...] [prompt...]  Open interactive session in @project (Fast Executor + Strong Subagents)
  br plan @<project> [prompt...]           Open interactive session in Plan Mode on Strong Orchestrator model
  br -c @<project>                         Continue most recent conversation in @project

Audit & Resume:
  br stats [--limit N]                     Show demand history, avg instructions/demand, stage tokens & Est. USD
  br resume [demand_id_prefix]             Resume most recent (or specified) audited demand & accumulate metrics

Management:
  br scan [dir...] [--depth N]             Auto-discover & register Git repositories under dir(s)
  br add <alias> [path]                    Register or update an @project alias (default path: cwd)
  br rm <alias>                            Remove an @project alias
  br list                                  List registered @projects
  br use <claude|agy|codex>                Set default CLI agent
  br models                                Show Fast/Strong stage model routing table
  br models set <agent>.<key> <value>      Customize model or effort (e.g. claude.strong_model opus)
  br models reset                          Reset model routing to defaults
  br doctor                                Show config, CLI availability, and registered projects

Launch Flags:
  -a, --agent <claude|agy|codex>           Override CLI agent for this session only
  --plan, --deep                           Launch main session in Plan/Strong Orchestrator tier
  --fast                                   Launch main session in Fast Executor tier (default)
  -c, --continue                           Resume most recent conversation in target @project
  -w, --worktree                           Start session in a managed Git worktree (claude/codex)
  --dry-run                                Print resolved cwd, tier, session_id, and exact CLI command as JSON
"""
    )


def handle_subcommand(cmd: str, rest: list[str], cfg: dict[str, Any]) -> int:
    if cmd in ("help", "-h", "--help"):
        print_help()
        return 0

    if cmd == "tui":
        return launch_cockpit()

    if cmd in ("stats", "history"):
        limit = 15
        if len(rest) >= 2 and rest[0] in ("-n", "--limit") and rest[1].isdigit():
            limit = int(rest[1])
        entries = load_ledger(ledger_path(config_path()))
        print(render_stats_report(entries, limit=limit))
        return 0

    if cmd == "resume":
        entries = load_ledger(ledger_path(config_path()))
        resumable = [e for e in reversed(entries) if e.get("native_session_id")]
        if not resumable:
            print("[br] No resumable demands with native session IDs found yet.", file=sys.stderr)
            return 1
        target = resumable[0]
        if rest:
            q = rest[0].lower()
            matched = [
                e
                for e in resumable
                if str(e.get("demand_id", "")).lower().startswith(q)
                or any(q in p.lower() for p in e.get("projects", []))
            ]
            if not matched:
                print(f"[br] No audited demand matching '{rest[0]}'. Run `br stats` to inspect.", file=sys.stderr)
                return 1
            target = matched[0]
        projs = target.get("projects", [])
        p_alias = projs[0] if projs else None
        p_cwd = Path(cfg["projects"].get(p_alias, target.get("cwd", ".")))
        extras = [(al, Path(cfg["projects"][al])) for al in projs[1:] if al in cfg["projects"]]
        rc, _ = launch_session_with_audit(
            cfg=cfg,
            agent=str(target.get("agent") or cfg["default_agent"]),
            tier=str(target.get("tier") or "fast"),
            primary_alias=p_alias,
            cwd=p_cwd,
            extra_projects=extras,
            prompt="",
            resume_session_id=str(target["native_session_id"]),
            resume_demand_id=str(target["demand_id"]),
        )
        return rc

    if cmd == "complete":
        prefix = (rest[0] if rest else "").strip("'\"")
        clean = prefix.lstrip("@").lower()
        candidates = [f"@{k}" for k in sorted(cfg["projects"].keys())]
        subcmds = [
            "tui",
            "plan",
            "stats",
            "resume",
            "scan",
            "add",
            "rm",
            "list",
            "use",
            "models",
            "doctor",
            "--agent",
            "--deep",
            "--continue",
            "--dry-run",
        ]
        pool = candidates if prefix.startswith("@") else (candidates + subcmds)
        for item in pool:
            target_s = item.lstrip("@").lower() if not prefix.startswith("-") else item.lower()
            if target_s.startswith(clean):
                print(item)
        return 0

    if cmd in ("list", "ls"):
        projects = sorted(cfg["projects"].items())
        if not projects:
            print("No @projects registered. Run `br scan <dir>` or `br add <alias> <path>`.")
            return 0
        for alias, path in projects:
            status = "" if Path(path).is_dir() else " (MISSING)"
            print(f"  @{alias:<20} -> {path}{status}")
        return 0

    if cmd == "add":
        if not rest:
            print("Usage: br add <alias> [path]", file=sys.stderr)
            return 1
        alias = normalize_alias(rest[0])
        target = Path(rest[1]).expanduser().resolve() if len(rest) > 1 else Path.cwd().resolve()
        if not target.is_dir():
            print(f"[br] Directory does not exist: {target}", file=sys.stderr)
            return 1
        cfg["projects"][alias] = str(target)
        save_config(cfg)
        print(f"Registered @{alias} -> {target}")
        return 0

    if cmd in ("rm", "remove"):
        if not rest:
            print("Usage: br rm <alias>", file=sys.stderr)
            return 1
        res = resolve_project_alias(rest[0], cfg["projects"])
        if not res:
            print(f"[br] Unknown project: {rest[0]}", file=sys.stderr)
            return 1
        del cfg["projects"][res[0]]
        save_config(cfg)
        print(f"Removed @{res[0]}")
        return 0

    if cmd == "scan":
        depth = 3
        roots: list[Path] = []
        i = 0
        while i < len(rest):
            if rest[i] == "--depth" and i + 1 < len(rest):
                depth = int(rest[i + 1])
                i += 2
            else:
                roots.append(Path(rest[i]).expanduser())
                i += 1
        if not roots:
            roots = [Path.cwd()]
        resolved_roots = [str(r.resolve()) for r in roots if r.is_dir()]
        if resolved_roots:
            existing_roots = set(cfg.get("scan_roots", []))
            cfg["scan_roots"] = sorted(existing_roots | set(resolved_roots))
        discovered = scan_repositories(roots, max_depth=depth)
        cfg["projects"].update(discovered)
        save_config(cfg)
        print(f"Discovered {len(discovered)} Git repository(ies):")
        for al, pt in sorted(discovered.items()):
            print(f"  @{al:<20} -> {pt}")
        return 0

    if cmd == "use":
        if not rest or rest[0].lower() not in SUPPORTED_AGENTS:
            print(f"Usage: br use <{'|'.join(SUPPORTED_AGENTS)}>", file=sys.stderr)
            return 1
        ag = rest[0].lower()
        cfg["default_agent"] = ag
        save_config(cfg)
        print(f"Default agent set to: {ag}")
        return 0

    if cmd == "models":
        if not rest:
            print(f"Config file: {config_path()}")
            print(f"Default CLI: {cfg['default_agent']}\n")
            for ag in SUPPORTED_AGENTS:
                p = cfg["agents"][ag]
                mark = "*" if ag == cfg["default_agent"] else " "
                extra = ""
                if ag == "claude" and p.get("hybrid_plan_model"):
                    extra = f" | plan-hybrid: {p['hybrid_plan_model']}"
                elif ag == "agy" and p.get("subagent_strong_tier"):
                    extra = f" | subagent-tier: {p['subagent_strong_tier']}"
                print(
                    f" {mark} [{ag:<6}] Fast: {p['fast_model']} ({p['fast_effort']})  ->  Strong: {p['strong_model']} ({p['strong_effort']}){extra}"
                )
            return 0
        if rest[0] == "reset":
            cfg["agents"] = json.loads(json.dumps(DEFAULT_AGENT_PROFILES))
            save_config(cfg)
            sync_claude_subagent_models(cfg["agents"]["claude"]["strong_model"])
            print("Reset model profiles to defaults.")
            return 0
        if rest[0] == "set" and len(rest) >= 3 and "." in rest[1]:
            ag, key = rest[1].split(".", 1)
            ag = ag.lower()
            val = rest[2]
            if ag not in SUPPORTED_AGENTS or key not in DEFAULT_AGENT_PROFILES[ag]:
                print(
                    f"Invalid key '{rest[1]}'. Valid keys for {ag}: {', '.join(DEFAULT_AGENT_PROFILES.get(ag, {}).keys())}",
                    file=sys.stderr,
                )
                return 1
            cfg["agents"][ag][key] = val
            save_config(cfg)
            print(f"Updated {ag}.{key} = {val}")
            if ag == "claude" and key == "strong_model":
                for sp in sync_claude_subagent_models(val):
                    print(f"  Synced Claude subagent model -> {sp}")
            return 0
        print("Usage: br models | br models set <agent>.<key> <value> | br models reset", file=sys.stderr)
        return 1

    if cmd == "doctor":
        entries = load_ledger(ledger_path(config_path()))
        print(f"Config path  : {config_path()}")
        print(f"Ledger path  : {ledger_path(config_path())} ({len(entries)} demand(s))")
        print(f"Default agent: {cfg['default_agent']} (stay_in_tui={cfg.get('stay_in_tui', True)})")
        print(f"Projects     : {len(cfg['projects'])} registered")
        for ag in SUPPORTED_AGENTS:
            found = shutil.which(ag)
            print(f"  CLI {ag:<6} : {found or 'NOT FOUND'}")
        return 0

    return -1


def main() -> int:
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    if hasattr(sys.stderr, "reconfigure"):
        sys.stderr.reconfigure(encoding="utf-8", errors="replace")

    cfg = load_config()
    argv = sys.argv[1:]
    if not argv:
        if sys.stdin.isatty() and sys.stdout.isatty():
            return launch_cockpit()
        print_help()
        return 0

    first = argv[0]
    if first in (
        "help",
        "-h",
        "--help",
        "tui",
        "stats",
        "history",
        "resume",
        "complete",
        "list",
        "ls",
        "add",
        "rm",
        "remove",
        "scan",
        "use",
        "models",
        "doctor",
    ):
        rc = handle_subcommand(first, argv[1:], cfg)
        if rc != -1:
            return rc

    agent = cfg["default_agent"]
    tier = "fast"
    continue_session = False
    use_worktree = False
    dry_run = False

    projects_selected: list[tuple[str, Path]] = []
    prompt_parts: list[str] = []
    collecting_prompt = False

    i = 0
    while i < len(argv):
        tok = argv[i]
        if not collecting_prompt:
            if tok in ("plan", "--plan", "--deep") and not projects_selected and not prompt_parts:
                tier = "plan"
                i += 1
                continue
            if tok in ("--plan", "--deep"):
                tier = "plan"
                i += 1
                continue
            if tok == "--fast":
                tier = "fast"
                i += 1
                continue
            if tok in ("-a", "--agent") and i + 1 < len(argv):
                cand = argv[i + 1].lower()
                if cand not in SUPPORTED_AGENTS:
                    print(f"[br] Unsupported agent '{cand}'. Use: {', '.join(SUPPORTED_AGENTS)}", file=sys.stderr)
                    return 1
                agent = cand
                i += 2
                continue
            if tok in ("-c", "--continue"):
                continue_session = True
                i += 1
                continue
            if tok in ("-w", "--worktree"):
                use_worktree = True
                i += 1
                continue
            if tok == "--dry-run":
                dry_run = True
                i += 1
                continue
            if tok == "--":
                collecting_prompt = True
                i += 1
                continue
            if tok.startswith("@"):
                res = resolve_project_alias(tok, cfg["projects"])
                if not res:
                    known = ", ".join(f"@{k}" for k in sorted(cfg["projects"].keys())[:10]) or "(none — run `br scan <dir>`)"
                    print(f"[br] Unknown project '{tok}'. Registered: {known}", file=sys.stderr)
                    return 1
                projects_selected.append((res[0], Path(res[1])))
                i += 1
                continue
            if not projects_selected:
                res = resolve_project_alias(tok, cfg["projects"])
                if res and tok.lower() in {k.lower() for k in cfg["projects"]}:
                    projects_selected.append((res[0], Path(res[1])))
                    i += 1
                    continue
            collecting_prompt = True

        prompt_parts.append(tok)
        i += 1

    prompt = " ".join(prompt_parts).strip()
    if projects_selected:
        primary_alias, primary_cwd = projects_selected[0]
        extras = projects_selected[1:]
    else:
        primary_alias, primary_cwd = None, Path.cwd().resolve()
        extras = []

    rc, _ = launch_session_with_audit(
        cfg=cfg,
        agent=agent,
        tier=tier,
        primary_alias=primary_alias,
        cwd=primary_cwd,
        extra_projects=extras,
        prompt=prompt,
        continue_session=continue_session,
        use_worktree=use_worktree,
        dry_run=dry_run,
    )
    return rc


if __name__ == "__main__":
    sys.exit(main())
