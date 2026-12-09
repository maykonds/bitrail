# BitRail — Lean Agent-Native Spec & Legacy Kit

**BitRail** transforms **Claude Code (`claude`)**, **Antigravity (`agy`)**, and **OpenAI Codex (`codex`)** with an on-demand, zero-bloat engineering workflow: **proportional Spec-Driven development**, **deterministic Git legacy impact mapping (0 tokens)**, **isolated Blind Critic review**, **line-budgeted architectural memory (`.bitrail/`)**, and **QA-ready Pull Requests** — with **zero wrapper tax** and **zero rigid gates blocking you on messy real-world toolchains**.

> *"Use zero ceremony when adding a log line. Pull in surgical specs, legacy co-change maps, and an unbiased Blind Critic when changing coupled systems."*

---

## Why Agent-Native BitRail (v2)?

- **Proportional Ceremony (0s overhead on small tasks):** Trivial 1–2 file tasks run directly in your native CLI guided only by a `< 60`-line `AGENTS.md`. Invoke skills **only** when complexity warrants them.
- **Messy-Repo Friendly:** Focused verification runs targeted module tests instead of stalling on flaky global suites, and `br-ship` automatically cleans dirty SDK/toolchain noise (`android/local.properties`, `Generated.xcconfig`, etc.) before commit.
- **True Blind Critic (Zero Confirmation Bias):** `br-critic` spawns an isolated, strictly read-only subagent that sees **only** your Spec, `git diff`, legacy callers, and `.bitrail/rules.md` — never your implementation chat history.
- **0-Token Legacy Impact & Memory Budgets:** Bundled zero-dependency Python stdlib helpers (`impact.py` and `check_memory.py`) uncover historical Git co-change coupling in `< 1.5s` and enforce strict line caps on `.bitrail/` memory.
- **1-Second Auto-Setup & Clean Uninstall:** Install globally across `claude`, `agy`, and `codex` (with live-link support so `git pull` updates everything) or bootstrap a shared team repository.

*(Looking for the original v1 Go/Bubble Tea FSM orchestrator? It is permanently preserved on branch `archive/v1-go-orchestrator` and tag `v0.2.0-v1-archive`.)*

---

## Quick Start (1-Command Auto-Setup)

### Windows (PowerShell)

```powershell
# Recommended: Global live-link install (NTFS junctions, no Admin required — git pull updates live!)
.\setup.ps1 -Link

# Or standard global copy install
.\setup.ps1

# Check detected CLIs and installation health
.\setup.ps1 -Doctor
```

### macOS / Linux (Bash)

```bash
chmod +x setup.sh

# Recommended: Global live-link install
./setup.sh --link

# Check detected CLIs and installation health
./setup.sh --doctor
```

### Team Repository Setup (Share via Git)

```powershell
# Windows: installs skills into .agents/skills/ (agy + codex) & .claude/ (claude) + memory skeleton
.\setup.ps1 -Project D:\Projects\my-app

# Or create ONLY the AGENTS.md + .bitrail/ memory skeleton (if teammates install skills globally)
.\setup.ps1 -Project D:\Projects\my-app -MemoryOnly
```

```bash
# macOS / Linux
./setup.sh --project /path/to/my-app
./setup.sh --project /path/to/my-app --memory-only
```

### Clean Uninstall

All skills use the `br-` namespace so removal never touches your other customizations:

```powershell
.\setup.ps1 -Uninstall
.\setup.ps1 -Project D:\Projects\my-app -Uninstall
```

```bash
./setup.sh --uninstall
./setup.sh --project /path/to/my-app --uninstall
```

---

## Daily Workflow: When to Use What

| Situation | What to Run | What Happens |
| --- | --- | --- |
| **First time in a repo** | `/br-init` *(or `"use br-init"`)* | Maps real manifests, targeted test commands, and toolchain noise files into `AGENTS.md` (<= 60 lines) + `.bitrail/{context,rules,decisions}.md`. |
| **Documenting a tricky legacy module** | `/br-init area billing` | Runs `impact.py` and writes `.bitrail/areas/billing.md` (`paths:` + `## Armadilhas`), loaded progressively only when touching those files. |
| **Trivial task** *(log variable, copy, 1-file fix)* | **Nothing!** Just ask the CLI directly | Agent reads `AGENTS.md`, edits directly, runs targeted test. Done in seconds. |
| **Checking hidden coupling before editing** | `/br-impact lib/billing/` | Computes 500-commit co-change partners, 90-day hotspots, external `git grep` callers, test coverage gaps, and matching `.bitrail/areas/*.md` (0 LLM tokens). |
| **Medium / complex / legacy demand** | `/br-spec <demand>` | Runs `br-impact`, asks <= 3–5 questions *only* if ambiguous, writes `.bitrail/specs/active/<slug>.md` (`Done When`, `Edge Cases`, `QA Scenarios`), pauses for `"ok"`, then implements flexibly. |
| **Pre-PR unbiased code review** | `/br-critic` | Spawns an isolated read-only subagent (`bitrail-critic` in Claude, `research` in AGY, review subagent in Codex) to audit `Spec + git diff + callers`. |
| **Clean commit & QA-ready PR** | `/br-ship` | Reverts dirty toolchain mutations (`local.properties`, etc.), checks `.bitrail/` line budgets, and generates/opens a structured QA PR (`gh` / `tea` / Markdown). |

---

## Repository Structure

```text
setup.ps1                                 Windows auto-setup (copy, -Link junctions, -Project, -Doctor, -Uninstall)
setup.sh                                  macOS/Linux auto-setup (copy, --link, --project, --doctor, --uninstall)
agents/claude/bitrail-critic.md           Native read-only Blind Critic subagent for Claude Code
skills/
  br-init/                                Repo memory bootstrap, legacy area mapping, & scripts/check_memory.py
  br-impact/                              Deterministic Git legacy impact map (scripts/impact.py)
  br-spec/                                On-demand proportional Discovery + Spec workflow
  br-critic/                              Multi-CLI isolated Blind Critic orchestrator & rubric
  br-ship/                                Toolchain hygiene cleaner & QA-ready PR generator
templates/repo-skeleton/                  Minimal AGENTS.md + CLAUDE.md + .bitrail/ skeleton for team repos
```

---

## Memory Line Budgets (Anti-Context-Bloat)

Validated deterministically by `python skills/br-init/scripts/check_memory.py --strict`:

- `AGENTS.md` — **<= 60 lines** (always-on entry point; `CLAUDE.md` imports `@AGENTS.md`)
- `.bitrail/context.md` — **<= 160 lines** (modules, entrypoints, boundaries)
- `.bitrail/rules.md` — **<= 120 lines** (invariants, targeted test commands, toolchain noise list)
- `.bitrail/decisions.md` — **<= 150 lines** (active ADRs)
- `.bitrail/areas/<area>.md` — **<= 100 lines each** (loaded on demand via `paths:` globs + `## Armadilhas`)
