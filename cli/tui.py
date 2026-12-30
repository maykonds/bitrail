#!/usr/bin/env python3
"""BitRail v2.3 Ultra-Lightweight Spotlight Contextual TUI (0 external dependencies, ANSI Tokyo Night)."""

from __future__ import annotations

import os
import re
import shutil
import sys
import time
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Callable

from telemetry import fmt_duration, fmt_tokens

ANSI_RE = re.compile(r"\x1b\[[0-9;?]*[A-Za-z]")

# Shift/Alt+Enter as sent by terminals with CSI-u (kitty/WezTerm/foot) or xterm modifyOtherKeys
WORD_SEQS = {
    "\x1b[1;5D": "WORD_LEFT",
    "\x1b[1;3D": "WORD_LEFT",
    "\x1b[5D": "WORD_LEFT",
    "\x1b[1;5C": "WORD_RIGHT",
    "\x1b[1;3C": "WORD_RIGHT",
    "\x1b[5C": "WORD_RIGHT",
    "\x1bOd": "WORD_LEFT",
    "\x1bOc": "WORD_RIGHT",
    "\x1bb": "WORD_LEFT",
    "\x1bf": "WORD_RIGHT",
}
NEWLINE_SEQS = ("\x1b[13;2u", "\x1b[13;3u", "\x1b[27;2;13~", "\x1b[27;3;13~")

# Tokyo Night ANSI 256-color palette
RESET = "\x1b[0m"
BOLD = "\x1b[1m"
FG_CYAN = "\x1b[38;5;117m"
FG_BLUE = "\x1b[38;5;111m"
FG_PURPLE = "\x1b[38;5;141m"
FG_GREEN = "\x1b[38;5;114m"
FG_YELLOW = "\x1b[38;5;221m"
FG_ORANGE = "\x1b[38;5;215m"
FG_RED = "\x1b[38;5;204m"
FG_TEXT = "\x1b[38;5;253m"
FG_DIM = "\x1b[38;5;103m"
FG_MUTED = "\x1b[38;5;242m"
FG_BORDER = "\x1b[38;5;60m"
BG_SEL = "\x1b[48;5;236m"
BG_SUB = "\x1b[48;5;234m"
BG_CURSOR = "\x1b[7m"

SKILL_SUGGESTIONS: list[tuple[str, str, str]] = [
    ("/br-spec", "Discovery + Spec", "(Subagente Forte pro/opus -> Execução Rápida)"),
    ("/br-critic", "Blind Critic", "(Revisão cega isolada read-only no modelo Forte)"),
    ("/br-ship", "Entrega QA", "(Limpa ruído local.properties + gera PR padronizada)"),
    ("/br-impact", "Mapa de Impacto", "(0 tokens: co-change Git, hotspots, chamadores)"),
    ("/br-specialize", "Skills do projeto", "(Mapeia fluxos reais e cria skills locais)"),
    ("/br-init", "Memória Enxuta", "(Gera AGENTS.md, .bitrail/ ou áreas de legado)"),
]


def visible_len(s: str) -> int:
    return len(ANSI_RE.sub("", s))


def fit_cell(s: str, width: int, fill_bg: str = "") -> str:
    """Truncates or right-pads an ANSI-styled string to exact visible `width`."""
    if width <= 0:
        return ""
    vlen = visible_len(s)
    if vlen <= width:
        pad = (fill_bg + (" " * (width - vlen)) + RESET) if (fill_bg and width > vlen) else (" " * (width - vlen))
        return s + pad

    out: list[str] = []
    seen = 0
    target = max(0, width - 1)
    idx = 0
    while idx < len(s) and seen < target:
        m = ANSI_RE.match(s, idx)
        if m:
            out.append(m.group(0))
            idx = m.end()
        else:
            out.append(s[idx])
            seen += 1
            idx += 1
    if fill_bg:
        out.append(fill_bg)
    if width >= 1 and seen < vlen:
        out.append("…")
    out.append(RESET)
    cur = visible_len("".join(out))
    if cur < width:
        out.append((fill_bg + (" " * (width - cur)) + RESET) if fill_bg else (" " * (width - cur)))
    return "".join(out)


@dataclass
class LaunchAction:
    kind: str  # "launch" | "resume" | "scan"
    agent: str = ""
    tier: str = "fast"
    projects: list[tuple[str, Path]] = field(default_factory=list)
    prompt: str = ""
    stay_after: bool = True
    demand_record: dict[str, Any] | None = None


class CockpitState:
    """Pure single-column Spotlight Contextual state machine (Prototype 1)."""

    def __init__(
        self,
        cfg: dict[str, Any],
        demands: list[dict[str, Any]],
        supported_agents: tuple[str, ...] = ("claude", "agy", "codex"),
        cwd: Path | None = None,
    ) -> None:
        self.cfg = cfg
        self.demands = list(reversed(demands))  # newest first
        self.supported_agents = supported_agents
        self.launch_cwd = (cwd or Path.cwd()).resolve()

        self.focus = "prompt"  # "prompt" (default immediate typing) | "list" (1-key nav)
        self.tier = "fast"  # "fast" | "plan"
        self.stay_after = bool(cfg.get("stay_in_tui", True))

        self.demand_idx = 0
        self.proj_idx = 0
        self.ac_idx = 0

        self.prompt = ""
        self.cursor = 0
        self.wrap_w = 80  # prompt soft-wrap width (updated on every render)
        self.status_msg = ""
        self.should_quit = False
        self.pending_delete = ""  # demand_id awaiting delete confirmation

    @property
    def active_agent(self) -> str:
        return str(self.cfg.get("default_agent", "claude"))

    def sorted_projects(self) -> list[tuple[str, str]]:
        return sorted(self.cfg.get("projects", {}).items(), key=lambda kv: kv[0])

    def reload_data(self, cfg: dict[str, Any], demands: list[dict[str, Any]], flash_msg: str = "") -> None:
        self.cfg = cfg
        self.demands = list(reversed(demands))
        projs = self.sorted_projects()
        if self.proj_idx >= len(projs):
            self.proj_idx = max(0, len(projs) - 1)
        if self.demand_idx >= len(self.demands):
            self.demand_idx = max(0, len(self.demands) - 1)
        if flash_msg:
            self.status_msg = flash_msg

    def current_token_span(self) -> tuple[int, int, str]:
        if not self.prompt or self.cursor == 0:
            return (self.cursor, self.cursor, "")
        left = self.prompt[: self.cursor]
        m = re.search(r"(\S+)$", left)
        if not m:
            return (self.cursor, self.cursor, "")
        start = m.start(1)
        end = self.cursor
        while end < len(self.prompt) and not self.prompt[end].isspace():
            end += 1
        return (start, end, self.prompt[start : self.cursor])

    def context_view(self) -> str:
        """Determines what the adaptive single bottom list displays: 'at' | 'slash' | 'demands' | 'projects'."""
        if self.focus == "prompt":
            _, _, tok = self.current_token_span()
            if tok.startswith("@"):
                return "at"
            if tok.startswith("/"):
                return "slash"
        if self.demands:
            return "demands"
        return "projects"

    def matching_projects(self) -> list[tuple[str, str]]:
        projs = self.sorted_projects()
        _, _, tok = self.current_token_span()
        if not tok.startswith("@"):
            return [(f"@{a}", p) for a, p in projs]
        q = tok[1:].lower().replace("-", "_")
        exact: list[tuple[str, str]] = []
        fuzzy: list[tuple[str, str]] = []
        for alias, p in projs:
            norm = alias.lower().replace("-", "_")
            item = (f"@{alias}", p)
            if norm.startswith(q):
                exact.append(item)
            elif q in norm:
                fuzzy.append(item)
        return exact + fuzzy

    def matching_skills(self) -> list[tuple[str, str, str]]:
        _, _, tok = self.current_token_span()
        if not tok.startswith("/"):
            return list(SKILL_SUGGESTIONS)
        q = tok.lower()
        return [s for s in SKILL_SUGGESTIONS if s[0].startswith(q)]

    def accept_completion(self) -> bool:
        view = self.context_view()
        if view == "at":
            items = self.matching_projects()
            if not items:
                return False
            chosen = items[min(self.ac_idx, len(items) - 1)][0]
        elif view == "slash":
            sitems = self.matching_skills()
            if not sitems:
                return False
            chosen = sitems[min(self.ac_idx, len(sitems) - 1)][0]
        elif view == "projects":
            projs = self.sorted_projects()
            if not projs:
                return False
            al, _ = projs[min(self.proj_idx, len(projs) - 1)]
            self._insert_text(f"@{al} ")
            self.focus = "prompt"
            return True
        else:
            return False

        start, end, _ = self.current_token_span()
        suffix = "" if (end < len(self.prompt) and self.prompt[end] == " ") else " "
        self.prompt = self.prompt[:start] + chosen + suffix + self.prompt[end:]
        self.cursor = start + len(chosen) + len(suffix)
        self.ac_idx = 0
        return True

    def effective_target_projects(self) -> tuple[list[tuple[str, Path]], str]:
        """Resolves target @projects (from leading @tokens -> cwd match -> selected demand -> first project)."""
        projs_map = self.cfg.get("projects", {})
        lower_lookup = {k.lower().replace("-", "_"): (k, Path(v)) for k, v in projs_map.items()}

        ordered: list[tuple[str, Path]] = []
        seen: set[str] = set()

        # Strip leading @project tokens only; keep the remaining text (incl. line breaks) intact
        rest = self.prompt.lstrip()
        while True:
            m = re.match(r"@(\S+)(?:\s+|$)", rest)
            if not m:
                break
            cand = m.group(1).lower().replace("-", "_")
            if cand not in lower_lookup:
                break
            if cand not in seen:
                seen.add(cand)
                ordered.append(lower_lookup[cand])
            rest = rest[m.end() :]
        clean_prompt = rest.strip()

        if ordered:
            return ordered, clean_prompt

        # Fallback 1: current working directory matches a registered project
        for al, p_str in projs_map.items():
            try:
                rp = Path(p_str).resolve()
                if self.launch_cwd == rp or rp in self.launch_cwd.parents:
                    return [(al, rp)], clean_prompt
            except Exception:
                pass

        # Fallback 2: project(s) of currently highlighted recent demand
        if self.demands:
            rec = self.demands[min(self.demand_idx, len(self.demands) - 1)]
            for al in rec.get("projects", []):
                key = al.lower().replace("-", "_")
                if key in lower_lookup and key not in seen:
                    seen.add(key)
                    ordered.append(lower_lookup[key])
            if ordered:
                return ordered, clean_prompt

        # Fallback 3: highlighted registered project
        plist = self.sorted_projects()
        if plist:
            al, pt = plist[min(self.proj_idx, len(plist) - 1)]
            return [(al, Path(pt))], clean_prompt

        return [(self.launch_cwd.name, self.launch_cwd)], clean_prompt

    def cycle_agent(self) -> None:
        cur = self.active_agent
        idx = self.supported_agents.index(cur) if cur in self.supported_agents else 0
        nxt = self.supported_agents[(idx + 1) % len(self.supported_agents)]
        self.cfg["default_agent"] = nxt
        self.status_msg = f"CLI ativo -> {nxt}"

    def toggle_tier(self) -> None:
        self.tier = "plan" if self.tier == "fast" else "fast"
        self.status_msg = f"Modo -> {self.tier.upper()}"

    def toggle_stay(self) -> None:
        self.stay_after = not self.stay_after
        self.cfg["stay_in_tui"] = self.stay_after
        self.status_msg = f"Stay: {'ON' if self.stay_after else 'OFF'}"

    def _build_resume_action(self) -> LaunchAction | None:
        if not self.demands:
            self.status_msg = "Nenhuma demanda recente para retomar."
            return None
        rec = self.demands[min(self.demand_idx, len(self.demands) - 1)]
        sid = str(rec.get("native_session_id", "")).strip()
        if not sid:
            self.status_msg = "Sem session ID nativo capturado nessa demanda."
            return None
        projs_map = self.cfg.get("projects", {})
        targets: list[tuple[str, Path]] = []
        for al in rec.get("projects", []):
            if al in projs_map:
                targets.append((al, Path(projs_map[al])))
        if not targets:
            cwd_str = str(rec.get("cwd", ""))
            if cwd_str:
                targets.append((Path(cwd_str).name, Path(cwd_str)))
        return LaunchAction(
            kind="resume",
            agent=str(rec.get("agent") or self.active_agent),
            tier=str(rec.get("tier") or "fast"),
            projects=targets,
            stay_after=self.stay_after,
            demand_record=rec,
        )

    def _insert_text(self, txt: str) -> None:
        self.prompt = self.prompt[: self.cursor] + txt + self.prompt[self.cursor :]
        self.cursor += len(txt)
        self.ac_idx = 0

    def _prompt_layout(self, width: int) -> tuple[list[tuple[int, int]], int, int]:
        """Visual rows [(start, end)) of the prompt (hard `\\n` + soft-wrap at `width`), cursor (row, col)."""
        w = max(1, width)
        rows: list[tuple[int, int]] = []
        cur_row, cur_col = 0, 0
        pos = 0
        for line in self.prompt.split("\n"):
            le = pos + len(line)
            starts = list(range(pos, le, w)) or [pos]
            for k, s in enumerate(starts):
                e = min(s + w, le)
                if s <= self.cursor < e or (k == len(starts) - 1 and s <= self.cursor <= e):
                    cur_row, cur_col = len(rows), self.cursor - s
                rows.append((s, e))
            pos = le + 1
        return rows, cur_row, cur_col

    def _move_vertical(self, delta: int) -> bool:
        """Moves cursor one visual row up/down keeping the column. False when already at the edge."""
        rows, r, c = self._prompt_layout(self.wrap_w)
        nr = r + delta
        if nr < 0 or nr >= len(rows):
            return False
        s, e = rows[nr]
        soft_wrapped = nr + 1 < len(rows) and rows[nr + 1][0] == e
        self.cursor = s + min(c, max(0, e - s - 1) if soft_wrapped else e - s)
        self.ac_idx = 0
        return True

    def _confirm_delete(self, key: str) -> LaunchAction | None:
        """Second keystroke of a delete: `d`/`y`/Delete confirms, anything else cancels and is swallowed."""
        did, self.pending_delete = self.pending_delete, ""
        rec = next((d for d in self.demands if d.get("demand_id") == did), None)
        if key in ("d", "y", "DELETE") and rec:
            return LaunchAction(kind="delete", demand_record=rec)
        self.status_msg = "Remoção cancelada."
        return None

    def handle_key(self, key: str) -> LaunchAction | None:
        if self.pending_delete:
            return self._confirm_delete(key)

        if key == "CTRL_C":
            if self.prompt:
                self.prompt = ""
                self.cursor = 0
                self.ac_idx = 0
                return None
            self.should_quit = True
            return None

        # Universal modifiers (work while typing or navigating list)
        if key in ("CTRL_A", "F2"):
            self.cycle_agent()
            return None
        if key in ("CTRL_P", "F3"):
            self.toggle_tier()
            return None
        if key in ("CTRL_X", "F4"):
            self.toggle_stay()
            return None
        if key == "CTRL_R":
            return self._build_resume_action()
        if key == "CTRL_S":
            return LaunchAction(kind="scan")

        if self.focus == "list":
            return self._handle_list_key(key)
        return self._handle_prompt_key(key)

    def _handle_list_key(self, key: str) -> LaunchAction | None:
        view = self.context_view()
        if key in ("q", "ESC", "CTRL_D"):
            self.should_quit = True
            return None
        if key == "a":
            self.cycle_agent()
            return None
        if key in ("m", "p"):
            self.toggle_tier()
            return None
        if key == "x":
            self.toggle_stay()
            return None
        if key == "s":
            return LaunchAction(kind="scan")
        if key in ("i", "TAB", "BACKSPACE"):
            self.focus = "prompt"
            return None
        if key == "NEWLINE":
            self.focus = "prompt"
            self._insert_text("\n")
            return None
        if key in ("@", "/"):
            self.focus = "prompt"
            self._insert_text(key)
            return None

        if view == "demands" and self.demands:
            if key in ("UP", "k"):
                if self.demand_idx == 0:
                    self.focus = "prompt"
                else:
                    self.demand_idx -= 1
            elif key in ("DOWN", "j"):
                self.demand_idx = min(len(self.demands) - 1, self.demand_idx + 1)
            elif key in ("r", "ENTER"):
                return self._build_resume_action()
            elif key in ("d", "DELETE"):
                rec = self.demands[min(self.demand_idx, len(self.demands) - 1)]
                self.pending_delete = str(rec.get("demand_id", ""))
                if self.pending_delete:
                    name = ",".join(f"@{p}" for p in rec.get("projects", [])) or Path(rec.get("cwd", ".")).name
                    self.status_msg = f"Remover demanda {name}? d/y confirma · outra tecla cancela"
            elif key == "o":
                targets, _ = self.effective_target_projects()
                return LaunchAction(
                    kind="launch",
                    agent=self.active_agent,
                    tier=self.tier,
                    projects=targets,
                    prompt="",
                    stay_after=self.stay_after,
                )
        else:
            projs = self.sorted_projects()
            if key in ("UP", "k"):
                if self.proj_idx == 0:
                    self.focus = "prompt"
                else:
                    self.proj_idx -= 1
            elif key in ("DOWN", "j") and projs:
                self.proj_idx = min(len(projs) - 1, self.proj_idx + 1)
            elif key == "ENTER" and projs:
                self.accept_completion()
        return None

    def _handle_prompt_key(self, key: str) -> LaunchAction | None:
        view = self.context_view()

        if key == "ESC":
            if self.prompt:
                self.prompt = ""
                self.cursor = 0
                self.ac_idx = 0
            else:
                self.should_quit = True
            return None

        if key == "NEWLINE":
            self._insert_text("\n")
            return None

        if view in ("at", "slash"):
            items_len =len(self.matching_projects()) if view == "at" else len(self.matching_skills())
            if key == "UP" and items_len:
                self.ac_idx = (self.ac_idx - 1) % items_len
                return None
            if key == "DOWN" and items_len:
                self.ac_idx = (self.ac_idx + 1) % items_len
                return None
            if key == "TAB" and items_len:
                self.accept_completion()
                return None
            if key == "ENTER" and items_len:
                _, _, tok = self.current_token_span()
                exact_pool = (
                    {it[0].lower() for it in self.matching_projects()}
                    if view == "at"
                    else {it[0].lower() for it in self.matching_skills()}
                )
                if tok.lower() not in exact_pool:
                    self.accept_completion()
                    return None

        # Multi-line prompt: UP/DOWN move between visual rows before falling back to demand/list navigation
        if key in ("UP", "DOWN") and self.prompt and self._move_vertical(-1 if key == "UP" else 1):
            return None

        # Empty prompt navigation transitions smoothly into list quick-keys on DOWN
        if not self.prompt:
            if key == "DOWN":
                self.focus = "list"
                return None
            if key == "UP" and self.demands:
                self.focus = "list"
                return None
            if key == "TAB":
                if view == "projects":
                    self.accept_completion()
                else:
                    self.focus = "list"
                return None

        if key == "UP" and self.demands:
            self.demand_idx = max(0, self.demand_idx - 1)
            return None
        if key == "DOWN" and self.demands:
            self.demand_idx = min(len(self.demands) - 1, self.demand_idx + 1)
            return None

        if key == "ENTER":
            targets, clean_p = self.effective_target_projects()
            # A leftover leading @alias was not resolved: don't launch in a fallback project
            unknown = re.match(r"@[\w-]+[,:;]?(?=\s|$)", clean_p)
            if unknown:
                self.status_msg = f"Projeto {unknown.group(0)} não encontrado. Ctrl+S para escanear ou br add"
                return None
            action = LaunchAction(
                kind="launch",
                agent=self.active_agent,
                tier=self.tier,
                projects=targets,
                prompt=clean_p,
                stay_after=self.stay_after,
            )
            self.prompt = ""
            self.cursor = 0
            self.ac_idx = 0
            return action

        if key == "LEFT":
            self.cursor = max(0, self.cursor - 1)
            self.ac_idx = 0
            return None
        if key == "RIGHT":
            self.cursor = min(len(self.prompt), self.cursor + 1)
            self.ac_idx = 0
            return None
        if key == "WORD_LEFT":
            m = re.search(r"\S+\s*$", self.prompt[: self.cursor])
            self.cursor = m.start() if m else 0
            self.ac_idx = 0
            return None
        if key == "WORD_RIGHT":
            m = re.compile(r"\s*\S+").match(self.prompt, self.cursor)
            self.cursor = m.end() if m else len(self.prompt)
            self.ac_idx = 0
            return None
        if key == "HOME":
            self.cursor = self.prompt.rfind("\n", 0, self.cursor) + 1
            self.ac_idx = 0
            return None
        if key == "END":
            nl = self.prompt.find("\n", self.cursor)
            self.cursor = len(self.prompt) if nl == -1 else nl
            self.ac_idx = 0
            return None
        if key == "BACKSPACE":
            if self.cursor > 0:
                self.prompt = self.prompt[: self.cursor - 1] + self.prompt[self.cursor :]
                self.cursor -= 1
                self.ac_idx = 0
            return None
        if key == "DELETE":
            if self.cursor < len(self.prompt):
                self.prompt = self.prompt[: self.cursor] + self.prompt[self.cursor + 1 :]
                self.ac_idx = 0
            return None
        if key == "CTRL_U":
            self.prompt = ""
            self.cursor = 0
            self.ac_idx = 0
            return None
        if key == "CTRL_W":
            if self.cursor > 0:
                left = self.prompt[: self.cursor].rstrip()
                wm = re.search(r"\s\S*$", left)
                new_pos = 0 if wm is None else wm.start() + 1
                self.prompt = self.prompt[:new_pos] + self.prompt[self.cursor :]
                self.cursor = new_pos
                self.ac_idx = 0
            return None

        if len(key) == 1 and key.isprintable():
            self._insert_text(key)
        return None

    # ==================== RENDERING (PROTOTYPE 1: SPOTLIGHT) ====================

    def render(self, cols: int, rows: int) -> str:
        cols = max(68, cols)
        rows = max(14, rows)
        inner = cols - 2

        ag = self.active_agent
        prof = self.cfg.get("agents", {}).get(ag, {})
        fast_m = self._short_model(prof.get("fast_model", "fast"))
        strong_m = self._short_model(prof.get("subagent_strong_tier") or prof.get("strong_model", "strong"))
        plan_m = self._short_model(prof.get("hybrid_plan_model") or prof.get("strong_model", "strong"))

        ag_str = f"{BOLD}{FG_CYAN}{ag}{RESET}"
        if self.tier == "fast":
            tier_str = f"{FG_GREEN}FAST ({fast_m}→{strong_m}){RESET}"
        else:
            tier_str = f"{FG_PURPLE}PLAN ({plan_m}){RESET}"
        stay_str = f"{FG_YELLOW if self.stay_after else FG_MUTED}Stay:{'ON' if self.stay_after else 'OFF'}{RESET}"

        lines: list[str] = []

        # Row 0: Unified Top Border
        title_l = f"{FG_BORDER}─{RESET} {BOLD}{FG_BLUE}BitRail{RESET} "
        title_r = f" {ag_str} {FG_MUTED}·{RESET} {tier_str} {FG_MUTED}·{RESET} {stay_str} {FG_BORDER}─{RESET}"
        max_r = max(0, inner - visible_len(title_l) - 1)
        if visible_len(title_r) > max_r:
            title_r = f" {ag_str} {FG_MUTED}·{RESET} {FG_GREEN if self.tier == 'fast' else FG_PURPLE}{self.tier.upper()}{RESET} {FG_BORDER}─{RESET}"
        dash_n = max(0, inner - visible_len(title_l) - visible_len(title_r))
        lines.append(f"{FG_BORDER}╭{RESET}{title_l}{FG_BORDER}{'─' * dash_n}{RESET}{title_r}{FG_BORDER}╮{RESET}")

        # Row 1..N: Prompt lines (multi-line, soft-wrapped)
        prompt_lines = self._render_prompt_lines(inner, max(1, min(8, rows // 3)))
        for pl in prompt_lines:
            lines.append(f"{FG_BORDER}│{RESET}{pl}{FG_BORDER}│{RESET}")

        # Row 2: Contextual Section Divider
        view = self.context_view()
        lines.append(self._render_section_divider(view, inner))

        # Body Rows: Adaptive Single List
        body_h = rows - 3 - len(prompt_lines)  # top(1) + prompt(N) + divider(1) + bottom_footer(1)
        if view == "at":
            body_lines = self._render_at_projects(inner, body_h)
        elif view == "slash":
            body_lines = self._render_slash_skills(inner, body_h)
        elif view == "demands":
            body_lines = self._render_recent_demands(inner, body_h)
        else:
            body_lines = self._render_initial_projects(inner, body_h)

        for bl in body_lines:
            lines.append(f"{FG_BORDER}│{RESET}{bl}{FG_BORDER}│{RESET}")

        # Final Row: Bottom Border with Embedded Key Hints
        lines.append(self._render_bottom_border(view, inner))
        return "\x1b[H" + "\r\n".join(lines[:rows])

    @staticmethod
    def _short_model(m: str) -> str:
        low = m.lower()
        for key in ("opusplan", "sonnet", "opus", "haiku", "carbon", "neon", "hydrogen", "pro", "flash", "sol"):
            if key in low:
                return key
        return m[:12]

    def _style_prompt_range(self, a: int, b: int) -> str:
        """Colorizes prompt[a:b] by whole-prompt tokens (@project cyan, /skill purple) so wrapped tokens keep color."""
        out: list[str] = []
        pos = a
        for m in re.finditer(r"\S+", self.prompt):
            ts, te = m.span()
            if te <= a:
                continue
            if ts >= b:
                break
            if ts > pos:
                out.append(f"{FG_TEXT}{self.prompt[pos:ts]}{RESET}")
            x, y = max(ts, a), min(te, b)
            color = FG_CYAN if m.group(0).startswith("@") else FG_PURPLE if m.group(0).startswith("/") else FG_TEXT
            out.append(f"{color}{self.prompt[x:y]}{RESET}")
            pos = y
        if pos < b:
            out.append(f"{FG_TEXT}{self.prompt[pos:b]}{RESET}")
        return "".join(out)

    def _render_prompt_lines(self, width: int, max_ph: int) -> list[str]:
        chevron = f" {BOLD}{FG_GREEN}❯{RESET} " if self.focus == "prompt" else f" {FG_MUTED}❯{RESET} "
        cont = f" {FG_MUTED}·{RESET} "
        self.wrap_w = max(8, width - 6)  # 3 (chevron) + 1 (cursor cell) + 2 (scroll-indicator margin)

        if not self.prompt:
            ph = "Digite @projeto, /br-spec ou escolha uma demanda abaixo..."
            if self.focus == "prompt":
                cur_ch = ph[0] if ph else " "
                rest_ph = ph[1:] if len(ph) > 1 else ""
                body = f"{FG_CYAN}{BG_CURSOR}{cur_ch}{RESET}{FG_MUTED}{rest_ph}{RESET}"
            else:
                body = f"{FG_MUTED}{ph}{RESET}"
            return [fit_cell(chevron + body, width)]

        rows, cur_row, cur_col = self._prompt_layout(self.wrap_w)
        ph_n = min(len(rows), max_ph)
        top = min(max(0, cur_row - ph_n + 1), len(rows) - ph_n)

        out: list[str] = []
        for r in range(top, top + ph_n):
            s, e = rows[r]
            if self.focus == "prompt" and r == cur_row:
                cur = s + cur_col
                cur_ch = self.prompt[cur] if cur < e else " "
                right = self._style_prompt_range(cur + 1, e) if cur < e else ""
                styled = f"{self._style_prompt_range(s, cur)}{FG_CYAN}{BG_CURSOR}{cur_ch}{RESET}{right}"
            else:
                styled = self._style_prompt_range(s, e)
            marker = " "
            if r == top and top > 0:
                marker = f"{FG_MUTED}↑{RESET}"
            elif r == top + ph_n - 1 and top + ph_n < len(rows):
                marker = f"{FG_MUTED}↓{RESET}"
            out.append(fit_cell((chevron if r == 0 else cont) + styled, width - 2) + marker + " ")
        return out

    def _render_section_divider(self, view: str, inner: int) -> str:
        targets, _ = self.effective_target_projects()
        t_label = " + ".join(f"{FG_CYAN}@{a}{RESET}" for a, _ in targets)

        if view == "at":
            hdr = f" {FG_DIM}Projetos (@){RESET} {FG_MUTED}(Tab completa · aceita múltiplos @app @api){RESET} "
        elif view == "slash":
            hdr = f" {FG_DIM}Skills BitRail{RESET} {FG_MUTED}(Tab completa · Target:{RESET} {t_label}{FG_MUTED}){RESET} "
        elif view == "demands":
            n_runs = len(self.demands)
            avg_i = sum(int(d.get("user_turns", 0)) for d in self.demands) / max(1, n_runs)
            tot_usd = sum(float(d.get("totals", {}).get("cost_usd", 0.0)) for d in self.demands)
            hdr = (
                f" {FG_DIM}Demandas Recentes{RESET} "
                f"{FG_MUTED}({n_runs} runs · média {avg_i:.1f} instr · ~${tot_usd:.2f} · Target:{RESET} {t_label}{FG_MUTED}){RESET} "
            )
        else:
            hdr = f" {FG_DIM}Projetos Registrados{RESET} {FG_MUTED}(Tab seleciona · Target:{RESET} {t_label}{FG_MUTED}){RESET} "

        prefix = f"{FG_BORDER}─{RESET}"
        max_hdr = max(0, inner - 2)
        if visible_len(hdr) > max_hdr:
            hdr = fit_cell(hdr, max_hdr)
        rem = max(0, inner - 1 - visible_len(hdr))
        return f"{FG_BORDER}├{RESET}{prefix}{hdr}{FG_BORDER}{'─' * rem}┤{RESET}"

    def _render_at_projects(self, width: int, height: int) -> list[str]:
        items = self.matching_projects()
        out: list[str] = []
        if not items:
            out.append(fit_cell(f"   {FG_MUTED}Nenhum @projeto encontrado. Use `br scan <pasta>` para registrar.{RESET}", width))
        else:
            sel = min(self.ac_idx, len(items) - 1)
            start = max(0, sel - height + 3) if sel >= height - 2 else 0
            for i in range(start, min(len(items), start + max(1, height - 2))):
                alias, path = items[i]
                is_hi = i == sel
                bg = BG_SEL if is_hi else ""
                ptr = f"{FG_GREEN}▸{RESET}{bg}" if is_hi else " "
                al_col = f"{BOLD}{FG_CYAN}" if is_hi else FG_CYAN
                row = f"{bg} {ptr} {al_col}{alias:<21}{RESET}{bg} {FG_DIM}{path}{RESET}"
                out.append(fit_cell(row, width, fill_bg=bg))

            if len(out) + 2 <= height:
                out.append(" " * width)
                tip = f"   {FG_MUTED}Dica: digite{RESET} {FG_CYAN}@app @api{RESET} {FG_MUTED}para anexar o 2º repositório com --add-dir{RESET}"
                out.append(fit_cell(tip, width))

        while len(out) < height:
            out.append(" " * width)
        return out[:height]

    def _render_slash_skills(self, width: int, height: int) -> list[str]:
        items = self.matching_skills()
        out: list[str] = []
        if not items:
            out.append(fit_cell(f"   {FG_MUTED}Nenhuma skill `/br-*` correspondente.{RESET}", width))
        else:
            sel = min(self.ac_idx, len(items) - 1)
            for i, (cmd, title, desc) in enumerate(items[:height]):
                is_hi = i == sel
                bg = BG_SEL if is_hi else ""
                ptr = f"{FG_GREEN}▸{RESET}{bg}" if is_hi else " "
                c_col = f"{BOLD}{FG_PURPLE}" if is_hi else FG_PURPLE
                row = f"{bg} {ptr} {c_col}{cmd:<13}{RESET}{bg} {FG_TEXT}{title}{RESET}{bg} {FG_DIM}{desc}{RESET}"
                out.append(fit_cell(row, width, fill_bg=bg))

        while len(out) < height:
            out.append(" " * width)
        return out[:height]

    def _render_initial_projects(self, width: int, height: int) -> list[str]:
        projs = self.sorted_projects()
        out: list[str] = []
        if not projs:
            out.append(fit_cell(f"   {FG_MUTED}Nenhum projeto registrado ainda. Pressione ^S para escanear.{RESET}", width))
        else:
            sel = min(self.proj_idx, len(projs) - 1)
            start = max(0, sel - height + 2) if sel >= height else 0
            for i in range(start, min(len(projs), start + height)):
                alias, path = projs[i]
                is_hi = i == sel
                bg = BG_SEL if (is_hi and self.focus == "list") else ""
                ptr = f"{FG_CYAN}▸{RESET}{bg}" if is_hi else " "
                row = f"{bg} {ptr} {FG_CYAN}@{alias:<20}{RESET}{bg} {FG_DIM}{path}{RESET}"
                out.append(fit_cell(row, width, fill_bg=bg))

        while len(out) < height:
            out.append(" " * width)
        return out[:height]

    def _render_recent_demands(self, width: int, height: int) -> list[str]:
        out: list[str] = []
        sel = min(self.demand_idx, len(self.demands) - 1)

        # Reserve 2 inline detail rows for the selected demand when height >= 5
        show_sub = height >= 5
        visible_slots = max(1, height - (2 if show_sub else 0))
        start = max(0, sel - visible_slots + 1) if sel >= visible_slots else 0

        for i in range(start, len(self.demands)):
            if len(out) >= height:
                break
            d = self.demands[i]
            is_sel = i == sel
            bg = BG_SEL if is_sel else ""
            ptr = f"{FG_CYAN}▸{RESET}{bg}" if is_sel else " "
            projs = ",".join(f"@{p}" for p in d.get("projects", [])) or Path(d.get("cwd", ".")).name
            ag = str(d.get("agent", ""))
            turns = int(d.get("user_turns", 0))
            tot = d.get("totals", {})
            tok = fmt_tokens(int(tot.get("total_tokens", 0)))
            cpct = float(tot.get("cache_hit_pct", 0.0))
            cost = float(tot.get("cost_usd", 0.0))
            dur = fmt_duration(float(d.get("duration_sec", 0.0)))

            t_col = FG_GREEN if turns <= 2 else (FG_YELLOW if turns <= 4 else FG_ORANGE)
            p_col = f"{BOLD}{FG_CYAN}" if is_sel else FG_CYAN
            row = (
                f"{bg} {ptr} {p_col}{projs:<16}{RESET}{bg} "
                f"{FG_PURPLE}{ag:<7}{RESET}{bg} "
                f"{t_col}{turns:>2} instr{RESET}{bg}   "
                f"{FG_TEXT}{tok:>6} tok{RESET}{bg} {FG_MUTED}({cpct:>2.0f}% cache){RESET}{bg}   "
                f"{FG_YELLOW}~${cost:.2f}{RESET}{bg}   {FG_DIM}{dur:>6}{RESET}"
            )
            out.append(fit_cell(row, width, fill_bg=bg))

            if is_sel and show_sub and len(out) < height:
                sub1 = self._format_stage_subline(d)
                out.append(fit_cell(f"{BG_SUB}   {FG_MUTED}└─{RESET}{BG_SUB} {sub1}", width, fill_bg=BG_SUB))
                if len(out) < height:
                    sess_n = int(d.get("sessions_count", 1))
                    sess_tag = f" ({sess_n} sessões)" if sess_n > 1 else ""
                    title = str(d.get("title", "(interactive session)"))
                    out.append(
                        fit_cell(
                            f"{BG_SUB}      {FG_MUTED}Prompt:{RESET}{BG_SUB} {FG_DIM}{title}{sess_tag}{RESET}",
                            width,
                            fill_bg=BG_SUB,
                        )
                    )

        while len(out) < height:
            out.append(" " * width)
        return out[:height]

    def _format_stage_subline(self, d: dict[str, Any]) -> str:
        stages = d.get("stages", [])
        if not stages:
            tot = d.get("totals", {})
            m_tok = fmt_tokens(int(tot.get("main_tokens", 0)))
            s_tok = fmt_tokens(int(tot.get("subagent_tokens", 0)))
            return f"{FG_DIM}Main:{RESET}{BG_SUB} {FG_TEXT}{m_tok}{RESET}{BG_SUB}  {FG_MUTED}│{RESET}{BG_SUB}  {FG_DIM}Subagents:{RESET}{BG_SUB} {FG_TEXT}{s_tok}{RESET}"

        chunks: list[str] = []
        short_names = {
            "main": "Main",
            "architect": "Architect",
            "critic": "Critic",
            "init": "Init",
            "subagent": "Subagent",
        }
        for st in stages[:3]:
            role = short_names.get(str(st.get("stage", "")), "Stage")
            mdl = self._short_model(str(st.get("model", "")))
            stok = fmt_tokens(int(st.get("total_tokens", 0)))
            scost = float(st.get("cost_usd", 0.0))
            chunks.append(
                f"{FG_DIM}{role}({mdl}):{RESET}{BG_SUB} {FG_TEXT}{stok}{RESET}{BG_SUB} {FG_MUTED}(${scost:.2f}){RESET}"
            )
        return f"  {FG_MUTED}│{RESET}{BG_SUB}  ".join(chunks)

    def _render_bottom_border(self, view: str, inner: int) -> str:
        if self.status_msg:
            msg = f" {FG_YELLOW}{self.status_msg}{RESET} "
            self.status_msg = ""
        elif self.focus == "list":
            msg = (
                f" {FG_CYAN}a{RESET} {FG_DIM}Agente{RESET} {FG_MUTED}·{RESET} "
                f"{FG_CYAN}m{RESET} {FG_DIM}Fast/Plan{RESET} {FG_MUTED}·{RESET} "
                f"{FG_CYAN}x{RESET} {FG_DIM}Stay{RESET} {FG_MUTED}·{RESET} "
                f"{FG_YELLOW}r/Enter{RESET} {FG_DIM}Resume{RESET} {FG_MUTED}·{RESET} "
                f"{FG_ORANGE}d{RESET} {FG_DIM}Remover{RESET} {FG_MUTED}·{RESET} "
                f"{FG_GREEN}@//{RESET} {FG_DIM}Digitar{RESET} {FG_MUTED}·{RESET} "
                f"{FG_MUTED}q Sair{RESET} "
            )
        elif view in ("at", "slash"):
            msg = (
                f" {FG_GREEN}Tab{RESET} {FG_DIM}Completar{RESET} {FG_MUTED}·{RESET} "
                f"{FG_GREEN}Enter{RESET} {FG_DIM}Iniciar{RESET} {FG_MUTED}·{RESET} "
                f"{FG_GREEN}⇧/⌥↵{RESET} {FG_DIM}Nova linha{RESET} {FG_MUTED}·{RESET} "
                f"{FG_CYAN}^A{RESET} {FG_DIM}Agente{RESET} {FG_MUTED}·{RESET} "
                f"{FG_MUTED}Esc Limpar{RESET} "
            )
        elif self.prompt:
            msg = (
                f" {FG_GREEN}Enter{RESET} {FG_DIM}Iniciar{RESET} {FG_MUTED}·{RESET} "
                f"{FG_GREEN}⇧/⌥↵ ^J{RESET} {FG_DIM}Nova linha{RESET} {FG_MUTED}·{RESET} "
                f"{FG_CYAN}^A{RESET} {FG_DIM}Agente{RESET} {FG_MUTED}·{RESET} "
                f"{FG_CYAN}^P{RESET} {FG_DIM}Fast/Plan{RESET} {FG_MUTED}·{RESET} "
                f"{FG_CYAN}^X{RESET} {FG_DIM}Stay{RESET} {FG_MUTED}·{RESET} "
                f"{FG_MUTED}Esc Limpar{RESET} "
            )
        else:
            esc_lbl = "Esc Limpar" if self.prompt else "Esc Sair"
            msg = (
                f" {FG_CYAN}^A{RESET} {FG_DIM}Agente{RESET} {FG_MUTED}·{RESET} "
                f"{FG_CYAN}^P{RESET} {FG_DIM}Fast/Plan{RESET} {FG_MUTED}·{RESET} "
                f"{FG_CYAN}^X{RESET} {FG_DIM}Stay{RESET} {FG_MUTED}·{RESET} "
                f"{FG_YELLOW}^R{RESET} {FG_DIM}Resume{RESET} {FG_MUTED}·{RESET} "
                f"{FG_GREEN}↓{RESET} {FG_DIM}Lista (a/m/r){RESET} {FG_MUTED}·{RESET} "
                f"{FG_MUTED}{esc_lbl}{RESET} "
            )

        prefix = f"{FG_BORDER}─{RESET}"
        max_m = max(0, inner - 2)
        if visible_len(msg) > max_m:
            msg = fit_cell(msg, max_m)
        rem = max(0, inner - 1 - visible_len(msg))
        return f"{FG_BORDER}╰{RESET}{prefix}{msg}{FG_BORDER}{'─' * rem}╯{RESET}"


class RawTerminal:
    """Context manager for zero-dependency raw console input & VT100 alternate screen."""

    def __init__(self) -> None:
        self._win_old_out_mode: int | None = None
        self._unix_old_termios: Any = None
        self._active = False

    def enter(self) -> None:
        if self._active:
            return
        if os.name == "nt":
            try:
                import ctypes

                k32 = ctypes.windll.kernel32
                handle = k32.GetStdHandle(-11)  # STD_OUTPUT_HANDLE
                mode = ctypes.c_uint32()
                if k32.GetConsoleMode(handle, ctypes.byref(mode)):
                    self._win_old_out_mode = mode.value
                    k32.SetConsoleMode(handle, mode.value | 0x0004)  # ENABLE_VIRTUAL_TERMINAL_PROCESSING
            except Exception:
                pass
        else:
            import termios
            import tty

            fd = sys.stdin.fileno()
            self._unix_old_termios = termios.tcgetattr(fd)
            tty.setraw(fd)

        sys.stdout.write("\x1b[?1049h\x1b[?25l\x1b[2J\x1b[H")
        sys.stdout.flush()
        self._active = True

    def leave(self) -> None:
        if not self._active:
            return
        sys.stdout.write("\x1b[?25h\x1b[0m\x1b[?1049l")
        sys.stdout.flush()
        if os.name == "nt":
            if self._win_old_out_mode is not None:
                try:
                    import ctypes

                    k32 = ctypes.windll.kernel32
                    k32.SetConsoleMode(k32.GetStdHandle(-11), self._win_old_out_mode)
                except Exception:
                    pass
        else:
            if self._unix_old_termios is not None:
                import termios

                termios.tcsetattr(sys.stdin.fileno(), termios.TCSADRAIN, self._unix_old_termios)
        self._active = False

    def read_key_batch(self) -> list[str]:
        if os.name == "nt":
            return self._read_windows()
        return self._read_unix()

    def _decode_win_one(self) -> str:
        import msvcrt

        ch = msvcrt.getwch()
        if ch in ("\x00", "\xe0"):
            code = msvcrt.getwch() if msvcrt.kbhit() else ""
            return {
                "H": "UP",
                "P": "DOWN",
                "K": "LEFT",
                "M": "RIGHT",
                "s": "WORD_LEFT",
                "t": "WORD_RIGHT",
                "G": "HOME",
                "O": "END",
                "S": "DELETE",
                "<": "F2",
                "=": "F3",
                ">": "F4",
            }.get(code, "")
        if ch == "\x1b":
            time.sleep(0.005)
            if msvcrt.kbhit():
                nxt = msvcrt.getwch()
                if nxt in ("\x7f", "\x08"):
                    return "CTRL_W"
                if nxt in ("\r", "\n"):
                    return "NEWLINE"
                if nxt == "[" and msvcrt.kbhit():
                    c2 = msvcrt.getwch()
                    if c2 in ("1", "2"):  # CSI-u / modifyOtherKeys Shift/Alt+Enter, or Ctrl+Arrow (CSI 1;5D)
                        seq = c2
                        while msvcrt.kbhit() and len(seq) < 10:
                            c3 = msvcrt.getwch()
                            seq += c3
                            if c3 in ("u", "~", "C", "D"):
                                break
                        if ("\x1b[" + seq) in WORD_SEQS:
                            return WORD_SEQS["\x1b[" + seq]
                        if ("\x1b[" + seq) in NEWLINE_SEQS:
                            return "NEWLINE"
                        return ""
                    if c2 == "3" and msvcrt.kbhit():
                        msvcrt.getwch()
                        return "DELETE"
                    return {"A": "UP", "B": "DOWN", "C": "RIGHT", "D": "LEFT", "H": "HOME", "F": "END"}.get(c2, "")
                if nxt == "O" and msvcrt.kbhit():
                    c2 = msvcrt.getwch()
                    return {"Q": "F2", "R": "F3", "S": "F4"}.get(c2, "")
            return "ESC"
        return self._map_common_char(ch)

    def _read_windows(self) -> list[str]:
        import msvcrt

        keys = [self._decode_win_one()]
        while msvcrt.kbhit():
            keys.append(self._decode_win_one())
        # Unmapped keys still reach handle_key, so they cancel a pending delete
        return [k or "UNKNOWN" for k in keys]

    def _read_unix(self) -> list[str]:
        import select

        fd = sys.stdin.fileno()
        raw = os.read(fd, 1024).decode("utf-8", errors="replace")
        keys: list[str] = []
        i = 0
        while i < len(raw):
            ch = raw[i]
            if ch == "\x1b":
                # Alt+Backspace (ESC + DEL/BS) => delete previous word, not ESC (which clears the prompt)
                if i + 1 < len(raw) and raw[i + 1] in ("\x7f", "\x08"):
                    keys.append("CTRL_W")
                    i += 2
                    continue
                # Alt+Enter / Shift+Enter => newline (ESC+CR, CSI-u, xterm modifyOtherKeys)
                if i + 1 < len(raw) and raw[i + 1] in ("\r", "\n"):
                    keys.append("NEWLINE")
                    i += 2
                    continue
                nl_seq = next((s for s in NEWLINE_SEQS if raw.startswith(s, i)), None)
                if nl_seq:
                    keys.append("NEWLINE")
                    i += len(nl_seq)
                    continue
                # Ctrl/Alt+Left/Right => word jump (xterm CSI 1;5/1;3, rxvt ESC O d/c, readline ESC b/f)
                word_seq = next((s for s in WORD_SEQS if raw.startswith(s, i)), None)
                if word_seq:
                    keys.append(WORD_SEQS[word_seq])
                    i += len(word_seq)
                    continue
                if i + 2 < len(raw) and raw[i + 1] == "[":
                    c2 = raw[i + 2]
                    if c2 == "3" and i + 3 < len(raw) and raw[i + 3] == "~":
                        keys.append("DELETE")
                        i += 4
                        continue
                    mapped = {"A": "UP", "B": "DOWN", "C": "RIGHT", "D": "LEFT", "H": "HOME", "F": "END"}.get(c2)
                    if mapped:
                        keys.append(mapped)
                        i += 3
                        continue
                if i + 2 < len(raw) and raw[i + 1] == "O":
                    mapped_f = {"Q": "F2", "R": "F3", "S": "F4"}.get(raw[i + 2])
                    if mapped_f:
                        keys.append(mapped_f)
                        i += 3
                        continue
                if not select.select([fd], [], [], 0.005)[0]:
                    keys.append("ESC")
                i += 1
                continue
            k = self._map_common_char(ch)
            if k:
                keys.append(k)
            i += 1
        return keys

    @staticmethod
    def _map_common_char(ch: str) -> str:
        if ch == "\r":
            return "ENTER"
        if ch == "\n":  # Ctrl+J (raw mode: real Enter is always \r)
            return "NEWLINE"
        if ch == "\t":
            return "TAB"
        if ch in ("\x08", "\x7f"):
            return "BACKSPACE"
        if ch == "\x01":
            return "CTRL_A"
        if ch == "\x03":
            return "CTRL_C"
        if ch == "\x04":
            return "CTRL_D"
        if ch == "\x10":
            return "CTRL_P"
        if ch == "\x12":
            return "CTRL_R"
        if ch == "\x13":
            return "CTRL_S"
        if ch == "\x15":
            return "CTRL_U"
        if ch == "\x17":
            return "CTRL_W"
        if ch == "\x18":
            return "CTRL_X"
        return ch


def run_cockpit_tui(
    load_state_fn: Callable[[], tuple[dict[str, Any], list[dict[str, Any]]]],
    save_cfg_fn: Callable[[dict[str, Any]], None],
    on_action_fn: Callable[[LaunchAction, dict[str, Any]], str],
) -> int:
    cfg, demands = load_state_fn()
    state = CockpitState(cfg=cfg, demands=demands)
    term = RawTerminal()

    try:
        term.enter()
        while not state.should_quit:
            tsize = shutil.get_terminal_size((92, 22))
            frame = state.render(tsize.columns, tsize.lines)
            sys.stdout.write(frame)
            sys.stdout.flush()

            batch = term.read_key_batch()
            prev_agent = state.active_agent
            prev_stay = state.stay_after

            triggered: LaunchAction | None = None
            for k in batch:
                act = state.handle_key(k)
                if act is not None:
                    triggered = act
                    break
                if state.pending_delete:  # draw the confirmation before reading any more keys
                    break

            if state.active_agent != prev_agent or state.stay_after != prev_stay:
                save_cfg_fn(state.cfg)

            if triggered is not None:
                if triggered.kind in ("scan", "delete"):  # in-place actions: stay in the Cockpit
                    msg = on_action_fn(triggered, state.cfg)
                    new_cfg, new_demands = load_state_fn()
                    state.reload_data(new_cfg, new_demands, flash_msg=msg)
                    sys.stdout.write("\x1b[2J")
                    continue

                term.leave()
                msg = on_action_fn(triggered, state.cfg)
                if not triggered.stay_after:
                    if msg:
                        print(msg)
                    return 0

                new_cfg, new_demands = load_state_fn()
                state.reload_data(new_cfg, new_demands, flash_msg=msg)
                state.demand_idx = 0
                state.focus = "prompt"
                term.enter()
        return 0
    finally:
        term.leave()
