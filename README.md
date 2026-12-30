# BitRail — Cockpit TUI, `br @project` Launcher & Agent-Native Kit

**BitRail** supercharges **Claude Code (`claude`)**, **Antigravity (`agy`)**, and **OpenAI Codex (`codex`)** with:
1. **Ultra-Lightweight Cockpit TUI (`br`, `< 50ms` startup, 0 external deps):** Visual `@project` & `/br-*` live autocomplete popup, 1-key agent switch (`a`), Fast/Plan toggle (`m`), multi-repo selection (`Space`), and `Stay: ON` suspension — handing **100% of the real terminal** to the official agent CLI (just like `lazygit` opens `nvim`) and returning cleanly when done!
2. **Zero-Token Demand & Stage Telemetry (`ledger.jsonl` + `br stats`):** Automatically reads native on-disk JSONL transcripts after every session to audit **how many human instructions/turns** a demand took, **exact tokens & cache hit %**, **Main (Fast) vs. Subagent (Strong) stage breakdown**, and **estimated API USD value** — with 1-key **`r` Resume** that accumulates metrics across follow-up sessions!
3. **Automatic Dual-Model Stage Balancing:** Main interactive sessions run snappy & cheap on the **Executor** model (`sonnet`, `gemini-4-carbon-medium`, `gpt-6.2-sol` medium), while `/br-spec` and `/br-critic` **automatically burst up to Strong read-only subagents** (`opus`, `pro`) for architecture and unbiased Blind Critic review.

> *"Zero ceremony and fast models when adding a log line. Surgical specs, 0-token Git co-change maps, top-tier reasoning subagents, and exact token/turn visibility when changing coupled systems."*

---

## Quick Start (1-Command Auto-Setup)

### Windows (PowerShell)

```powershell
.\setup.ps1 -Link
. $PROFILE                 # Reload current PowerShell tab (new tabs load automatically)
br scan D:\Projects        # Auto-discover all your Git repositories in < 0.5s
br                         # Launch the BitRail Cockpit TUI!
```

### macOS / Linux (Bash / Zsh)

```bash
chmod +x setup.sh && ./setup.sh --link
source ~/.bashrc           # or ~/.zshrc
br scan ~/Projects
br                         # Launch the BitRail Cockpit TUI!
```

---

## Spotlight Cockpit TUI (`br`) Keybindings

Launch anytime by typing **`br`** from any folder — the prompt (`❯`) opens **immediately ready to type**, while the single adaptive list below automatically switches between **Recent Demands & Stage Audit**, **`@projects`**, and **`/br-*` skills**:

| Key | Action |
| --- | --- |
| `@<text>` / `/<text>` + `Tab` | Live filter & autocomplete `@projects` (supports multi-repo `@app @api`) or `/br-*` skills |
| `Enter` | Launch native interactive CLI (`claude`, `agy`, or `codex`) in resolved `@project(s)` |
| `Ctrl+A` *(or `F2`, or `a` in list)* | Cycle active CLI (`claude` -> `agy` -> `codex`) |
| `Ctrl+P` *(or `F3`, or `m` in list)* | Toggle stage mode: **`FAST`** *(Executor + Strong Subagents)* <-> **`PLAN`** *(Full Strong Plan Mode)* |
| `Ctrl+X` *(or `F4`, or `x` in list)* | Toggle **`Stay:ON`** *(return to Cockpit & show audit)* <-> **`Stay:OFF`** *(exit & print 1-line receipt)* |
| `Ctrl+R` *(or `r` in list)* | **Resume** the highlighted conversation and accumulate turns + tokens into that demand |
| `d` *(or `Delete`, in list)* | **Remove** the highlighted demand from the ledger (press `d`/`y` to confirm; the CLI transcript is kept) |
| `↓` *(when prompt is empty)* | Focus the Recent Demands list for single-key navigation (`a`, `m`, `x`, `r`, `d`, `s`, `q`) |
| `Esc` | Clears typed prompt (or quits Cockpit when prompt is already empty) |

---

## Direct CLI Commands (`br @project` & `br stats`)

Prefer launching straight from the command line? Every direct run is **also audited automatically** on exit:

```bash
# Jump straight into a quick task from any folder (prints 1-line token/turn receipt on exit)
br @bill "add correlation_id to payment error log"

# Multi-repo demand: opens in @bill and mounts @mdev_server via --add-dir
br @bill @mdev_server "/br-spec sync invoice status payload"

# Deep interactive planning session (Claude uses `opusplan`: Opus in Plan -> auto-Sonnet on edit!)
br plan @bill "redesign offline sync queue"

# View demand audit table (avg human instructions/demand, cache %, Main vs Subagent tokens, Est. USD)
br stats

# Resume the most recent audited demand from anywhere
br resume

# Switch default CLI or customize Fast / Strong model pairs
br use agy
br models
br models set agy.fast_model gemini-4-hydrogen-medium
```

---

## On-Demand Skills (`br-*`)

| Skill | Stage Model | Purpose |
| --- | --- | --- |
| **`/br-init`** | Fast *(+ Strong optional)* | Maps real manifests, targeted module test commands, and SDK noise files (`android/local.properties`, etc.) into `AGENTS.md` (`<= 60` lines) + `.bitrail/`. Use `/br-init area <name>` for `.bitrail/areas/<name>.md`. |
| **`/br-impact`** | **0 Tokens** (Git plumbing) | Runs `impact.py` (`< 1.5s`): 500-commit co-change partners, 90-day hotspots, external `git grep` callers, test coverage gaps, and matching `.bitrail/areas/*.md`. |
| **`/br-spec`** | **Strong Subagent -> Fast Dev** | Runs `br-impact`, bursts to `bitrail-architect` (`opus` / `pro`), asks `<= 3–5` questions *only* if ambiguous, writes `.bitrail/specs/active/<slug>.md`, pauses for `"ok"`, then implements on the Fast session model. |
| **`/br-critic`** | **Strong Read-Only Subagent** | Spawns an isolated `bitrail-critic` (`opus` / `pro`) seeing **only** `Spec + git diff + callers + rules.md` (zero confirmation bias). |
| **`/br-ship`** | Fast Session | Reverts auto-mutated toolchain noise (`local.properties`, `Generated.xcconfig`), checks `.bitrail/` line budgets (`check_memory.py`), and packages/opens a QA-ready PR (`gh` / `tea` / Markdown). |

---

## Project-specific skills with /br-specialize

Run `/br-specialize scan` in a project session for a read-only shortlist. Run
`/br-specialize` for initial setup or `/br-specialize offline sync` to target one workflow.
The local Python helper samples filenames and the last 80 Git commits. The agent reads selected
code and tests to identify decisions, failure modes and focused checks. A scan alone never creates skills.

Edit the source recipes under `.bitrail/specialists/`. Each generates a project skill under
`.agents/skills/` and `.claude/skills/`. Clients without native discovery can follow a short
task-specific pointer in `AGENTS.md`. See [the cockpit example](.bitrail/specialists/br-local-cockpit.json).
The generator is installed globally. Each specialist belongs only to its repository.

Use `/br-specialize check` to detect stale evidence or divergent copies. Run
`/br-specialize refresh` after changing a workflow. Resolve manual edits before regenerating.
Review the recipes and both copies together. In BitRail worktrees include them in the base branch
before expecting other demands to discover them. Start a fresh agent session after installation.

## Team Sharing & Clean Uninstall

```powershell
.\setup.ps1 -Project D:\Projects\my-app
.\setup.ps1 -Doctor
.\setup.ps1 -Uninstall
```

*(Original v1 Go/Bubble Tea FSM orchestrator is archived on branch `archive/v1-go-orchestrator` and tag `v0.2.0-v1-archive`.)*
