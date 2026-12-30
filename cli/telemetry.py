#!/usr/bin/env python3
"""Zero-token post-session telemetry & demand audit ledger for Claude Code, Antigravity (agy), and Codex."""

from __future__ import annotations

import json
import os
import re
import time
import uuid
from datetime import datetime
from pathlib import Path
from typing import Any

# Reference API rates (USD per 1M tokens) for efficiency benchmarking; overridable in config.json["pricing"]
DEFAULT_PRICING_PER_1M: list[tuple[str, dict[str, float]]] = [
    ("opus", {"in": 5.00, "cached": 0.50, "cache_write": 6.25, "out": 25.00}),
    ("sonnet", {"in": 3.00, "cached": 0.30, "cache_write": 3.75, "out": 15.00}),
    ("haiku", {"in": 0.80, "cached": 0.08, "cache_write": 1.00, "out": 4.00}),
    ("neon", {"in": 1.25, "cached": 0.125, "cache_write": 0.00, "out": 10.00}),
    ("orchestrator", {"in": 1.25, "cached": 0.125, "cache_write": 0.00, "out": 10.00}),
    ("pro", {"in": 1.25, "cached": 0.125, "cache_write": 0.00, "out": 10.00}),
    ("carbon", {"in": 0.30, "cached": 0.03, "cache_write": 0.00, "out": 2.50}),
    ("hydrogen", {"in": 0.15, "cached": 0.015, "cache_write": 0.00, "out": 1.25}),
    ("flash", {"in": 0.15, "cached": 0.015, "cache_write": 0.00, "out": 1.25}),
    ("gpt", {"in": 2.50, "cached": 0.25, "cache_write": 0.00, "out": 10.00}),
    ("sol", {"in": 2.50, "cached": 0.25, "cache_write": 0.00, "out": 10.00}),
]

UUID_RE = re.compile(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}", re.IGNORECASE)


def ledger_path(cfg_file: Path) -> Path:
    return cfg_file.parent / "ledger.jsonl"


def estimate_cost_usd(
    model: str,
    uncached_in: int,
    cached_in: int,
    cache_write: int,
    out_tok: int,
    custom_pricing: dict[str, dict[str, float]] | None = None,
) -> float:
    m_low = (model or "").lower()
    rates = {"in": 2.00, "cached": 0.20, "cache_write": 2.50, "out": 10.00}
    if custom_pricing:
        for key, r in custom_pricing.items():
            if key.lower() in m_low:
                rates = {**rates, **r}
                break
    else:
        for key, r in DEFAULT_PRICING_PER_1M:
            if key in m_low:
                rates = r
                break
    cost = (
        (uncached_in * rates.get("in", 0.0))
        + (cached_in * rates.get("cached", 0.0))
        + (cache_write * rates.get("cache_write", 0.0))
        + (out_tok * rates.get("out", 0.0))
    ) / 1_000_000.0
    return round(cost, 4)


def fmt_tokens(n: int) -> str:
    if n >= 1_000_000:
        return f"{n / 1_000_000:.2f}M"
    if n >= 1_000:
        return f"{n / 1_000:.1f}k"
    return str(n)


def fmt_duration(sec: float) -> str:
    s = max(0, int(round(sec)))
    if s < 60:
        return f"{s}s"
    m, rem = divmod(s, 60)
    if m < 60:
        return f"{m}m{rem:02d}s"
    h, m2 = divmod(m, 60)
    return f"{h}h{m2:02d}m"


def _agy_brain_dir() -> Path:
    return Path.home() / ".gemini" / "antigravity-cli" / "brain"


def _codex_sessions_dir() -> Path:
    base = Path(os.environ.get("CODEX_HOME") or (Path.home() / ".codex"))
    return base / "sessions"


def _claude_projects_dir() -> Path:
    return Path.home() / ".claude" / "projects"


def capture_pre_launch_snapshot(
    agent: str,
    cwd: Path,
    existing_session_id: str | None = None,
    continue_flag: bool = False,
) -> dict[str, Any]:
    now = time.time()
    snap: dict[str, Any] = {
        "agent": agent,
        "cwd": str(cwd.resolve()),
        "launch_ts": now,
        "session_id": existing_session_id,
        "before_mtimes": {},
    }
    if agent == "claude":
        if not existing_session_id and not continue_flag:
            snap["session_id"] = str(uuid.uuid4())
        proj_root = _claude_projects_dir()
        if proj_root.is_dir():
            mtimes: dict[str, float] = {}
            for jf in proj_root.glob("*/*.jsonl"):
                try:
                    st = jf.stat()
                    if now - st.st_mtime < 86400 * 7:
                        mtimes[str(jf)] = st.st_mtime
                except Exception:
                    pass
            snap["before_mtimes"] = mtimes

    elif agent == "agy":
        brain = _agy_brain_dir()
        if brain.is_dir():
            mtimes = {}
            for d in brain.iterdir():
                tf = d / ".system_generated" / "logs" / "transcript.jsonl"
                if tf.is_file():
                    try:
                        mtimes[d.name] = tf.stat().st_mtime
                    except Exception:
                        pass
            snap["before_mtimes"] = mtimes

    elif agent == "codex":
        sdir = _codex_sessions_dir()
        if sdir.is_dir():
            mtimes = {}
            for jf in sdir.rglob("rollout-*.jsonl"):
                try:
                    st = jf.stat()
                    if now - st.st_mtime < 86400 * 7:
                        mtimes[str(jf)] = st.st_mtime
                except Exception:
                    pass
            snap["before_mtimes"] = mtimes

    return snap


def _classify_subagent_stage(text: str) -> str:
    low = text.lower()
    if "blind critic" in low or "bitrail-critic" in low or "verdict:" in low or "br-critic" in low:
        return "critic"
    if "spec architect" in low or "bitrail-architect" in low or "ready_for_spec" in low or "br-spec" in low:
        return "architect"
    if "br-init" in low or "memory bootstrap" in low:
        return "init"
    return "subagent"


def _is_genuine_claude_user_turn(obj: dict[str, Any]) -> bool:
    if obj.get("type") != "user" or obj.get("isSidechain") or obj.get("toolUseResult"):
        return False
    msg = obj.get("message")
    if not isinstance(msg, dict) or msg.get("role") != "user":
        return False
    content = msg.get("content")
    if isinstance(content, str):
        return bool(content.strip())
    if isinstance(content, list):
        has_text = False
        for blk in content:
            if isinstance(blk, dict):
                if blk.get("type") == "tool_result":
                    return False
                if blk.get("type") == "text" and str(blk.get("text", "")).strip():
                    has_text = True
        return has_text
    return False


def _parse_claude_jsonl_usage(path: Path) -> tuple[int, dict[str, dict[str, int]], str]:
    """Returns (user_turns, usage_by_model, first_user_text)."""
    user_turn_keys: set[str] = set()
    requests: dict[str, tuple[str, dict[str, int]]] = {}
    first_text = ""

    for idx, ln in enumerate(path.read_text(encoding="utf-8", errors="replace").splitlines()):
        if not ln.strip():
            continue
        try:
            obj = json.loads(ln)
        except Exception:
            continue

        if obj.get("type") == "user":
            msg = obj.get("message") if isinstance(obj.get("message"), dict) else {}
            content = msg.get("content", "")
            if not first_text:
                if isinstance(content, str):
                    first_text = content[:400]
                elif isinstance(content, list):
                    for b in content:
                        if isinstance(b, dict) and b.get("type") == "text":
                            first_text = str(b.get("text", ""))[:400]
                            break
            if _is_genuine_claude_user_turn(obj):
                key = str(obj.get("promptId") or obj.get("uuid") or idx)
                user_turn_keys.add(key)

        elif obj.get("type") == "assistant":
            msg = obj.get("message")
            if not isinstance(msg, dict):
                continue
            usage = msg.get("usage")
            if not isinstance(usage, dict):
                continue
            req_id = str(obj.get("requestId") or msg.get("id") or f"row_{idx}")
            model = str(msg.get("model") or "sonnet")
            requests[req_id] = (
                model,
                {
                    "uncached_in": int(usage.get("input_tokens", 0) or 0),
                    "cache_write": int(usage.get("cache_creation_input_tokens", 0) or 0),
                    "cached_in": int(usage.get("cache_read_input_tokens", 0) or 0),
                    "out": int(usage.get("output_tokens", 0) or 0),
                },
            )

    by_model: dict[str, dict[str, int]] = {}
    for model, u in requests.values():
        acc = by_model.setdefault(model, {"uncached_in": 0, "cache_write": 0, "cached_in": 0, "out": 0, "calls": 0})
        acc["uncached_in"] += u["uncached_in"]
        acc["cache_write"] += u["cache_write"]
        acc["cached_in"] += u["cached_in"]
        acc["out"] += u["out"]
        acc["calls"] += 1

    return len(user_turn_keys), by_model, first_text


def parse_claude_file(main_jsonl: Path) -> dict[str, Any]:
    session_id = main_jsonl.stem
    user_turns, main_by_model, _ = _parse_claude_jsonl_usage(main_jsonl)
    stages: list[dict[str, Any]] = []
    for model, u in main_by_model.items():
        stages.append({"stage": "main", "label": "Main Executor", "model": model, **u})

    sub_dir = main_jsonl.parent / session_id / "subagents"
    if sub_dir.is_dir():
        sub_agg: dict[tuple[str, str], dict[str, int]] = {}
        for sf in sorted(sub_dir.glob("*.jsonl")):
            _, sub_models, first_txt = _parse_claude_jsonl_usage(sf)
            role = _classify_subagent_stage(first_txt)
            for model, u in sub_models.items():
                acc = sub_agg.setdefault(
                    (role, model), {"uncached_in": 0, "cache_write": 0, "cached_in": 0, "out": 0, "calls": 0}
                )
                for k in ("uncached_in", "cache_write", "cached_in", "out", "calls"):
                    acc[k] += u[k]
        label_map = {
            "architect": "Spec Architect (Subagent)",
            "critic": "Blind Critic (Subagent)",
            "init": "Memory Architect (Subagent)",
            "subagent": "Subagent",
        }
        for (role, model), u in sub_agg.items():
            stages.append({"stage": role, "label": label_map.get(role, "Subagent"), "model": model, **u})

    return {"native_session_id": session_id, "user_turns": user_turns, "stages": stages}


def _parse_agy_transcript_file(tf: Path) -> tuple[int, dict[str, dict[str, int]], list[tuple[str, str]], str]:
    user_turns = 0
    steps: dict[int, tuple[str, dict[str, int]]] = {}
    subagent_refs: list[tuple[str, str]] = []
    first_input = ""

    for idx, ln in enumerate(tf.read_text(encoding="utf-8", errors="replace").splitlines()):
        if not ln.strip():
            continue
        try:
            obj = json.loads(ln)
        except Exception:
            continue
        t = obj.get("type")
        if t == "USER_INPUT":
            user_turns += 1
            if not first_input:
                first_input = str(obj.get("content", ""))[:400]
        elif t == "PLANNER_RESPONSE":
            step_idx = int(obj.get("step_index", idx))
            model = str(obj.get("model") or "gemini-4")
            steps[step_idx] = (
                model,
                {
                    "uncached_in": int(obj.get("input_tokens", 0) or 0),
                    "cache_write": 0,
                    "cached_in": int(obj.get("cache_read_tokens", 0) or 0),
                    "out": int(obj.get("output_tokens", 0) or 0),
                },
            )
        if "invoke_subagent" in ln or "conversationId" in ln:
            for m in UUID_RE.finditer(ln):
                sub_id = m.group(0).lower()
                subagent_refs.append((sub_id, ln[:500]))

    by_model: dict[str, dict[str, int]] = {}
    for model, u in steps.values():
        acc = by_model.setdefault(model, {"uncached_in": 0, "cache_write": 0, "cached_in": 0, "out": 0, "calls": 0})
        for k in ("uncached_in", "cache_write", "cached_in", "out"):
            acc[k] += u[k]
        acc["calls"] += 1

    return user_turns, by_model, subagent_refs, first_input


def parse_agy_conversation(conv_id: str) -> dict[str, Any]:
    brain = _agy_brain_dir()
    tf = brain / conv_id / ".system_generated" / "logs" / "transcript.jsonl"
    if not tf.is_file():
        return {"native_session_id": conv_id, "user_turns": 0, "stages": []}

    user_turns, main_models, sub_refs, _ = _parse_agy_transcript_file(tf)
    stages: list[dict[str, Any]] = []
    for model, u in main_models.items():
        stages.append({"stage": "main", "label": "Main Executor", "model": model, **u})

    seen_subs: set[str] = {conv_id.lower()}
    sub_agg: dict[tuple[str, str], dict[str, int]] = {}
    for sub_id, hint_ln in sub_refs:
        if sub_id in seen_subs:
            continue
        sub_tf = brain / sub_id / ".system_generated" / "logs" / "transcript.jsonl"
        if not sub_tf.is_file():
            continue
        seen_subs.add(sub_id)
        _, sub_models, _, sub_first = _parse_agy_transcript_file(sub_tf)
        role = _classify_subagent_stage(hint_ln + " " + sub_first)
        for model, u in sub_models.items():
            acc = sub_agg.setdefault(
                (role, model), {"uncached_in": 0, "cache_write": 0, "cached_in": 0, "out": 0, "calls": 0}
            )
            for k in ("uncached_in", "cache_write", "cached_in", "out", "calls"):
                acc[k] += u[k]

    label_map = {
        "architect": "Spec Architect (Subagent)",
        "critic": "Blind Critic (Subagent)",
        "init": "Memory Architect (Subagent)",
        "subagent": "Subagent",
    }
    for (role, model), u in sub_agg.items():
        stages.append({"stage": role, "label": label_map.get(role, "Subagent"), "model": model, **u})

    return {"native_session_id": conv_id, "user_turns": user_turns, "stages": stages}


def parse_codex_file(rollout_path: Path) -> dict[str, Any]:
    session_id = ""
    m_uuid = UUID_RE.search(rollout_path.stem)
    if m_uuid:
        session_id = m_uuid.group(0)

    current_model = "gpt-6.2-sol"
    root_turns: set[str] = set()
    user_msg_count = 0
    responses: dict[str, tuple[str, str, dict[str, int]]] = {}
    subagent_turns: set[str] = set()

    for idx, ln in enumerate(rollout_path.read_text(encoding="utf-8", errors="replace").splitlines()):
        if not ln.strip():
            continue
        try:
            obj = json.loads(ln)
        except Exception:
            continue

        t = obj.get("type")
        pay = obj.get("payload") if isinstance(obj.get("payload"), dict) else {}

        if t == "session_meta":
            session_id = str(pay.get("session_id") or pay.get("id") or session_id)
        elif t == "world_state":
            st = pay.get("state") if isinstance(pay.get("state"), dict) else {}
            if st.get("model"):
                current_model = str(st["model"])
        elif t == "event_msg":
            et = pay.get("type")
            if et == "thread_settings_applied":
                ts = pay.get("thread_settings") if isinstance(pay.get("thread_settings"), dict) else {}
                if ts.get("model"):
                    current_model = str(ts["model"])
            elif et == "task_started":
                attr = pay.get("turn_attribution") if isinstance(pay.get("turn_attribution"), dict) else {}
                turn_id = str(pay.get("turn_id") or "")
                if attr.get("parent_turn_id"):
                    if turn_id:
                        subagent_turns.add(turn_id)
                else:
                    if turn_id:
                        root_turns.add(turn_id)
        elif t == "response_item" and pay.get("type") == "message" and pay.get("role") == "user":
            user_msg_count += 1
        elif t == "token_usage_record":
            resp_id = str(pay.get("response_id") or f"resp_{idx}")
            turn_id = str(pay.get("turn_id") or "")
            u = pay.get("usage") if isinstance(pay.get("usage"), dict) else {}
            raw_in = int(u.get("input_tokens", 0) or 0)
            cached = int(u.get("cached_input_tokens", 0) or 0)
            uncached = max(0, raw_in - cached)
            cwrite = int(u.get("cache_write_input_tokens", 0) or 0)
            out = int(u.get("output_tokens", 0) or 0)
            stage_role = "subagent" if turn_id in subagent_turns else "main"
            responses[resp_id] = (
                stage_role,
                current_model,
                {"uncached_in": uncached, "cache_write": cwrite, "cached_in": cached, "out": out},
            )

    agg: dict[tuple[str, str], dict[str, int]] = {}
    for role, model, u in responses.values():
        acc = agg.setdefault(
            (role, model), {"uncached_in": 0, "cache_write": 0, "cached_in": 0, "out": 0, "calls": 0}
        )
        for k in ("uncached_in", "cache_write", "cached_in", "out"):
            acc[k] += u[k]
        acc["calls"] += 1

    stages: list[dict[str, Any]] = []
    for (role, model), u in agg.items():
        lbl = "Main Executor" if role == "main" else "Subagent"
        stages.append({"stage": role, "label": lbl, "model": model, **u})

    turns = len(root_turns) if root_turns else user_msg_count
    return {"native_session_id": session_id, "user_turns": turns, "stages": stages}


def collect_session_audit(
    snap: dict[str, Any],
    ended_at: float,
    custom_pricing: dict[str, dict[str, float]] | None = None,
) -> dict[str, Any]:
    agent = snap["agent"]
    launch_ts = float(snap["launch_ts"])
    before: dict[str, float] = snap.get("before_mtimes", {})
    sid = snap.get("session_id")
    parsed: dict[str, Any] = {"native_session_id": sid or "", "user_turns": 0, "stages": []}

    if agent == "claude":
        proj_root = _claude_projects_dir()
        target_file: Path | None = None
        if sid and proj_root.is_dir():
            matches = list(proj_root.glob(f"*/{sid}.jsonl"))
            if matches:
                target_file = matches[0]
        if target_file is None and proj_root.is_dir():
            # Fallback when --continue picked an existing session UUID
            changed: list[tuple[float, Path]] = []
            for jf in proj_root.glob("*/*.jsonl"):
                try:
                    mt = jf.stat().st_mtime
                    if mt >= launch_ts - 1.0 and mt > before.get(str(jf), 0.0):
                        changed.append((mt, jf))
                except Exception:
                    pass
            if changed:
                changed.sort(key=lambda x: x[0], reverse=True)
                target_file = changed[0][1]
        if target_file and target_file.is_file():
            parsed = parse_claude_file(target_file)

    elif agent == "agy":
        brain = _agy_brain_dir()
        target_conv = sid
        if not target_conv and brain.is_dir():
            new_convs: list[tuple[float, str]] = []
            updated_convs: list[tuple[float, str]] = []
            for d in brain.iterdir():
                tf = d / ".system_generated" / "logs" / "transcript.jsonl"
                if not tf.is_file():
                    continue
                try:
                    mt = tf.stat().st_mtime
                except Exception:
                    continue
                if d.name not in before and mt >= launch_ts - 2.0:
                    new_convs.append((mt, d.name))
                elif mt > before.get(d.name, 0.0) and mt >= launch_ts:
                    updated_convs.append((mt, d.name))
            if new_convs:
                new_convs.sort(reverse=True)
                target_conv = new_convs[0][1]
            elif updated_convs:
                updated_convs.sort(reverse=True)
                target_conv = updated_convs[0][1]
        if target_conv:
            parsed = parse_agy_conversation(target_conv)

    elif agent == "codex":
        sdir = _codex_sessions_dir()
        target_rollout: Path | None = None
        if sid and sdir.is_dir():
            for jf in sdir.rglob(f"*{sid}*.jsonl"):
                target_rollout = jf
                break
        if target_rollout is None and sdir.is_dir():
            candidates: list[tuple[float, Path]] = []
            norm_cwd = Path(snap["cwd"]).resolve().as_posix().lower()
            for jf in sdir.rglob("rollout-*.jsonl"):
                try:
                    mt = jf.stat().st_mtime
                except Exception:
                    continue
                if mt >= launch_ts - 2.0 and mt > before.get(str(jf), 0.0):
                    # Prefer exact cwd match in session_meta first line
                    bonus = 0.0
                    try:
                        with jf.open("r", encoding="utf-8", errors="replace") as fh:
                            first_ln = fh.readline()
                        meta = json.loads(first_ln).get("payload", {})
                        mcwd = str(meta.get("cwd", "")).replace("\\", "/").lower()
                        if mcwd == norm_cwd:
                            bonus = 10_000.0
                    except Exception:
                        pass
                    candidates.append((mt + bonus, jf))
            if candidates:
                candidates.sort(key=lambda x: x[0], reverse=True)
                target_rollout = candidates[0][1]
        if target_rollout and target_rollout.is_file():
            parsed = parse_codex_file(target_rollout)

    return finalize_audit_metrics(parsed, launch_ts, ended_at, custom_pricing)


def finalize_audit_metrics(
    parsed: dict[str, Any],
    started_at: float,
    ended_at: float,
    custom_pricing: dict[str, dict[str, float]] | None = None,
) -> dict[str, Any]:
    tot_uncached = 0
    tot_cwrite = 0
    tot_cached = 0
    tot_out = 0
    tot_cost = 0.0
    main_tok = 0
    sub_tok = 0

    enriched_stages: list[dict[str, Any]] = []
    for st in parsed.get("stages", []):
        u_in = int(st.get("uncached_in", 0))
        c_wr = int(st.get("cache_write", 0))
        c_in = int(st.get("cached_in", 0))
        out = int(st.get("out", 0))
        cost = estimate_cost_usd(st.get("model", ""), u_in, c_in, c_wr, out, custom_pricing)
        stage_total = u_in + c_wr + c_in + out
        tot_uncached += u_in
        tot_cwrite += c_wr
        tot_cached += c_in
        tot_out += out
        tot_cost += cost
        if st.get("stage") == "main":
            main_tok += stage_total
        else:
            sub_tok += stage_total
        enriched_stages.append({**st, "total_tokens": stage_total, "cost_usd": cost})

    total_in_all = tot_uncached + tot_cwrite + tot_cached
    total_tokens = total_in_all + tot_out
    cache_hit_pct = round((tot_cached / total_in_all) * 100.0, 1) if total_in_all > 0 else 0.0

    return {
        "native_session_id": parsed.get("native_session_id", ""),
        "user_turns": int(parsed.get("user_turns", 0)),
        "duration_sec": round(max(0.0, ended_at - started_at), 1),
        "stages": enriched_stages,
        "totals": {
            "uncached_in": tot_uncached,
            "cache_write": tot_cwrite,
            "cached_in": tot_cached,
            "out": tot_out,
            "total_tokens": total_tokens,
            "main_tokens": main_tok,
            "subagent_tokens": sub_tok,
            "cache_hit_pct": cache_hit_pct,
            "cost_usd": round(tot_cost, 4),
        },
    }


def load_ledger(lpath: Path) -> list[dict[str, Any]]:
    if not lpath.is_file():
        return []
    entries: list[dict[str, Any]] = []
    for ln in lpath.read_text(encoding="utf-8", errors="replace").splitlines():
        if ln.strip():
            try:
                entries.append(json.loads(ln))
            except Exception:
                pass
    return entries


def save_ledger(lpath: Path, entries: list[dict[str, Any]]) -> None:
    lpath.parent.mkdir(parents=True, exist_ok=True)
    tmp = lpath.with_suffix(".jsonl.tmp")
    body = "".join(json.dumps(e, ensure_ascii=False) + "\n" for e in entries)
    tmp.write_text(body, encoding="utf-8")
    os.replace(tmp, lpath)


def remove_demand_record(lpath: Path, demand_id: str) -> bool:
    """Drops one demand from the ledger. The agent's native transcript is left untouched."""
    entries = load_ledger(lpath)
    kept = [e for e in entries if e.get("demand_id") != demand_id]
    if not demand_id or len(kept) == len(entries):
        return False
    save_ledger(lpath, kept)
    return True


def upsert_demand_record(
    lpath: Path,
    agent: str,
    tier: str,
    projects: list[str],
    cwd: str,
    initial_prompt: str,
    audit: dict[str, Any],
    resume_demand_id: str | None = None,
) -> dict[str, Any]:
    entries = load_ledger(lpath)
    now_iso = datetime.now().strftime("%Y-%m-%d %H:%M:%S")
    native_sid = audit.get("native_session_id", "")

    target_idx: int | None = None
    if resume_demand_id:
        for i, e in enumerate(entries):
            if e.get("demand_id") == resume_demand_id:
                target_idx = i
                break
    if target_idx is None and native_sid:
        for i, e in enumerate(entries):
            if e.get("native_session_id") == native_sid and e.get("agent") == agent:
                target_idx = i
                break

    if target_idx is not None:
        prev = entries[target_idx]
        sessions_count = int(prev.get("sessions_count", 1)) + 1
        cum_duration = round(float(prev.get("duration_sec", 0.0)) + float(audit.get("duration_sec", 0.0)), 1)
        # Transcript contains full cumulative conversation turns & tokens for that native_session_id
        record = {
            **prev,
            "updated_at": now_iso,
            "native_session_id": native_sid or prev.get("native_session_id", ""),
            "sessions_count": sessions_count,
            "user_turns": max(int(prev.get("user_turns", 0)), int(audit.get("user_turns", 0))),
            "duration_sec": cum_duration,
            "stages": audit.get("stages") or prev.get("stages", []),
            "totals": audit.get("totals") or prev.get("totals", {}),
        }
        entries[target_idx] = record
    else:
        did = datetime.now().strftime("%Y%m%d-%H%M%S") + "-" + str(uuid.uuid4())[:4]
        title = (initial_prompt or "").strip().splitlines()[0] if (initial_prompt or "").strip() else "(interactive session)"
        record = {
            "demand_id": did,
            "created_at": now_iso,
            "updated_at": now_iso,
            "agent": agent,
            "tier": tier,
            "projects": projects,
            "cwd": cwd,
            "title": title[:120],
            "native_session_id": native_sid,
            "sessions_count": 1,
            "user_turns": int(audit.get("user_turns", 0)),
            "duration_sec": float(audit.get("duration_sec", 0.0)),
            "stages": audit.get("stages", []),
            "totals": audit.get("totals", {}),
        }
        entries.append(record)

    save_ledger(lpath, entries)
    return record


def format_audit_receipt(rec: dict[str, Any]) -> str:
    projs = " ".join(f"@{p}" for p in rec.get("projects", [])) or Path(rec.get("cwd", ".")).name
    tot = rec.get("totals", {})
    turns = rec.get("user_turns", 0)
    tok = fmt_tokens(int(tot.get("total_tokens", 0)))
    cache_pct = tot.get("cache_hit_pct", 0.0)
    main_t = fmt_tokens(int(tot.get("main_tokens", 0)))
    sub_t = fmt_tokens(int(tot.get("subagent_tokens", 0)))
    cost = float(tot.get("cost_usd", 0.0))
    dur = fmt_duration(float(rec.get("duration_sec", 0.0)))
    return (
        f"[br audit] {projs} ({rec.get('agent')}/{rec.get('tier')}) | "
        f"{turns} instr | {tok} tok ({cache_pct:.0f}% cache | main: {main_t}, subagents: {sub_t}) | "
        f"~${cost:.2f} | {dur}"
    )


def render_stats_report(entries: list[dict[str, Any]], limit: int = 15) -> str:
    if not entries:
        return "No audited demands yet. Run `br` or `br @project \"...\"` to start tracking!"

    recent = list(reversed(entries))[:limit]
    total_demands = len(entries)
    total_turns = sum(int(e.get("user_turns", 0)) for e in entries)
    total_tok = sum(int(e.get("totals", {}).get("total_tokens", 0)) for e in entries)
    total_sub_tok = sum(int(e.get("totals", {}).get("subagent_tokens", 0)) for e in entries)
    total_cost = sum(float(e.get("totals", {}).get("cost_usd", 0.0)) for e in entries)
    avg_turns = total_turns / total_demands if total_demands else 0.0

    lines = [
        "=== BitRail Demand & Token Audit ===",
        f"Demands: {total_demands}  |  Avg Instructions/Demand: {avg_turns:.1f}  |  "
        f"Total Tokens: {fmt_tokens(total_tok)} (Subagents: {fmt_tokens(total_sub_tok)})  |  Est. API Value: ~${total_cost:.2f}",
        "",
        f"{'Date/Time':<16} {'Project(s)':<18} {'CLI':<7} {'Instr':>5} {'Tokens':>8} {'Cache':>6} {'Main/Sub':<15} {'Est.USD':>8} {'Time':>7}  Title",
        "-" * 116,
    ]
    for e in recent:
        dt = str(e.get("updated_at", ""))[5:16]
        projs = ",".join(f"@{p}" for p in e.get("projects", []))[:17] or Path(e.get("cwd", ".")).name[:17]
        ag = str(e.get("agent", ""))[:6]
        turns = int(e.get("user_turns", 0))
        tot = e.get("totals", {})
        tok = fmt_tokens(int(tot.get("total_tokens", 0)))
        cpct = f"{float(tot.get('cache_hit_pct', 0.0)):.0f}%"
        ms = f"{fmt_tokens(int(tot.get('main_tokens', 0)))}/{fmt_tokens(int(tot.get('subagent_tokens', 0)))}"
        cost = f"${float(tot.get('cost_usd', 0.0)):.2f}"
        dur = fmt_duration(float(e.get("duration_sec", 0.0)))
        title = str(e.get("title", ""))[:26]
        lines.append(f"{dt:<16} {projs:<18} {ag:<7} {turns:>5} {tok:>8} {cpct:>6} {ms:<15} {cost:>8} {dur:>7}  {title}")
    return "\n".join(lines)
