# BitRail — Blueprint · Implement · Test on Rails

**BitRail** is a spec-driven development orchestrator written in **Go** with an interactive terminal UI (`lazygit`/`lazydocker`-style via Bubble Tea) and a headless CLI. It coordinates local AI CLI agents (`claude`, `agy`, `codex`) in single-shot headless mode (`-p`), guiding every task through a deterministic finite state machine (FSM) with **disk-backed handoffs**, **`git worktree` isolation**, **Dual Gate verification (deterministic checks + Blind Critic)**, **living architectural memory (`.bitrail/`)**, and **deterministic Git/PR delivery (0 tokens)**.

> *"BitRail is not designed to maximize the use of AI. It is designed to minimize the intelligence required to deliver correct software."*

---

## Why BitRail?

- **Token efficiency & predictability:** Local Go pre-flight (`< 500 ms`, 0 tokens), single-shot `-p` invocations without bloated chat history, and deterministic Git/PR delivery (0 tokens).
- **No open-ended autonomous loops:** Strict circuit breakers (`max_fix_passes: 1`); persistent failures transition to `ESCALATED` for human review instead of burning tokens.
- **Safety & isolation by default:** Analysis phases (`Discovery`, `Spec`, `Blind Critic`, `Init-Repo`) run in `read-only` mode; code changes happen in an isolated `git worktree` per `@project`, guarded by a Diff Scope Guard and explicit human checkpoints.
- **Dual-Model Routing + Blind Critic:** A stronger `orchestrator` model plans, writes specs, reviews, and consolidates; a faster `executor` model implements. The *Blind Critic* evaluates only `05-spec.md`, `git diff`, and `06-gate1.json` to avoid confirmation bias.
- **Living architectural memory & Repository Authority:** Target repositories maintain `.bitrail/{project.yaml,context.md,rules.md,decisions.md}` and `.bitrail/specs/INDEX.md` (auto-rotated to `ARCHIVE.md` above 50 entries) with progressive disclosure and a line-count Budget Guard.
- **Ceremony tiers & QA-ready PRs:** Choose `inspect`, `fast` (with opt-in `--allow-legacy-fast` capped at 2 files), `standard`, or `strict` (architectural: requires `impact_map`, `edge_cases`, and LLM consolidation). Generated PRs include `Done When`, `Edge Cases`, `QA Scenarios`, and `Risks` directly in the PR body.
- **Concurrent, auditable & resumable sessions:** Every run persists its full artifact trail atomically in `~/.bitrail/runs/YYYY-MM-DD_NN-<slug>/` and can be resumed from its last checkpoint.

---

## Prerequisites

- **Git** (with `git worktree` support)
- At least one supported CLI agent installed and available in `PATH`: `claude`, `agy`, or `codex`
- **Go `1.24+`** *(only if building from source)*
- **GitHub CLI (`gh`)** or **Gitea CLI (`tea`)** *(optional, required only for `commit_push_pr` delivery)*

---

## Installation

### From GitHub Releases

Download the binary for your platform (`linux`, `darwin`, `windows` / `amd64`, `arm64`) from the [Releases](../../releases) page, make it executable, and place it in your `PATH`.

### From Source

```bash
go build -ldflags="-s -w" ./cmd/bitrail
```

### Initialize Global Workspace

```bash
bitrail init
```

`bitrail init` creates `~/.bitrail/` with default templates (`config.yaml`, `projects.yaml`, `repo-bitrail/PR_TEMPLATE.md`, and `skills/`).

---

## Quick Start

1. **Initialize BitRail:**
   ```bash
   bitrail init
   ```
2. **Choose your workflow:**
   - **Zero-Config (inside any Git repository):** Run directly from a repo directory without pre-registration:
     ```bash
     bitrail run "fix bug"
     ```
   - **Registered Multi-Repo Workspace:** Launch `bitrail`, focus `[2] Projects (@)` (press `2`), and press `a` to add a repository (or edit `~/.bitrail/projects.yaml` directly).
3. **Bootstrap repository memory (optional):**
   Analyze an existing project in read-only mode to generate `AGENTS.md` and `.bitrail/`:
   ```bash
   bitrail init-repo my-project
   ```
4. **Run a demand (registered projects):**
   - **Interactive TUI:** Run `bitrail`, press `n`, type `@my-project <your task>`, and follow the checkpoints.
   - **Headless CLI:**
     ```bash
     bitrail run "@my-project fix webhook signature validation"
     ```

---

## Sessions & Workflow

### How Sessions Work

Each demand creates an isolated **run** identified by `YYYY-MM-DD_NN-<slug>`:

- **State & Artifacts:** Stored atomically in `~/.bitrail/runs/<run_id>/` (`meta.json`, `01-context.md` through `09-delivery.json`).
- **Isolated Worktree:** Edits run inside `~/.bitrail/worktrees/<run_id>/<project>/`, keeping your main working tree untouched until delivery.
- **Concurrency:** In the TUI, multiple sessions can run concurrently (`guardrails.max_concurrent_runs: 3` by default, up to `8`; extra demands are queued automatically).
- **Resuming Sessions:** Interrupted, failed, cancelled, or `ESCALATED` runs can be resumed from their last saved artifacts and worktree:
  - In the TUI: select the run in `[1] Demands` and press `r` (with optional instructions for the Executor).
  - In the CLI:
    ```bash
    bitrail resume <run_id>
    bitrail resume --instructions "focus on pkg/auth/token.go" <run_id>
    ```
- **Post-Delivery Follow-ups:** When testing a `DONE` delivery reveals a defect or needs a small adjustment, report it and BitRail triages **only those items** against the delivered code (no new Discovery/Spec), commits on the same branch (the open PR updates) or on a new branch if it was already merged:
  - In the TUI: select the `DONE` run and press `f`.
  - In the CLI: `bitrail followup <run_id> "login returns 500 when the password is empty" --attach crash.log`

### Execution Flow (8-Phase FSM)

```text
@project(s) + prompt
   │
   ▼
1. PREFLIGHT (Go, 0 tokens) ────────────► 01-context.md
   │
   ▼
2. DISCOVERY (Orchestrator, read-only) ─► 02-discovery.md + 03-questions.json
   │
   ├─► 3. AWAITING_ANSWERS (Human) ─────► 04-answers.json  (skipped if ready_for_spec)
   ▼
4. SPEC (Orchestrator, read-only) ──────► 05-spec.json + 05-spec.md
   │
   ├─► AWAITING_SPEC_APPROVAL (Human: approve / revise / cancel)
   ▼
5. EXECUTE (Executor in git worktree) ──► 06-execution.log
   │
   ▼
6. DUAL GATE
   ├─ Gate 1 (Go: checks + Diff Scope Guard) ─► 06-gate1.json
   └─ Gate 2 (Blind Critic, read-only) ───────► 07-review.json
   │   └─ Failure: max 1 FIX_PASS ──► persistent failure -> ESCALATED
   ▼
7. CONSOLIDATE (Orchestrator) ──────────► As-Built Spec + .bitrail/ + Budget Guard
   │
   ├─► AWAITING_DELIVERY_APPROVAL (Human: Git/PR strategy)
   ▼
8. DELIVERY (Go, 0 tokens) ─────────────► Branch, atomic commits, push & PR -> DONE
```

---

## Interactive TUI (`bitrail`)

Launch the TUI with `bitrail` or `bitrail tui`:

| Key | Action |
| --- | --- |
| `1` / `2` / `3` / `4` or `Tab` | Switch focus between `[1] Demands`, `[2] Projects (@)`, `[3] Agents`, and Details |
| `[` / `]` | Switch detail tabs (`Summary`, `Questions`, `Spec`, `Logs -p`, `Diff & PR`) |
| `n` | Open **New Demand** modal (with `@project` autocomplete) |
| `r` | Resume selected failed/interrupted/escalated run |
| `a` / `e` / `d` | Add, edit, or delete projects when `[2] Projects (@)` is focused |
| `Enter` | On `[2]`: start demand for project; on `[3]`: set active agent in `config.yaml` |
| `Ctrl+K` | Open Command Palette |
| `b` | Toggle focus/zoom on side panel |
| `R` | Reload runs, projects, and config from disk |
| `?` | Show full keyboard reference |
| `Ctrl+C` | Cancel selected active run (`kill -pgid`); press twice with no active run to quit |

**Human Checkpoints in the TUI:**
- **Questions:** `↑`/`↓` select option, `Space` toggle, `Enter` confirm & next, `←`/`→` navigate questions, `e` add note, `Ctrl+S` submit all.
- **Spec Approval:** `a` approve, `r` revise with feedback, `x` cancel.
- **Delivery Approval:** `↑`/`↓` choose strategy (`commit_push_pr`, `commit_push`, `commit_only`, `discard`), `Enter` execute.

---

## CLI Reference

```bash
# Launch the interactive TUI
bitrail [--home <dir>]
bitrail tui [--home <dir>]

# Initialize ~/.bitrail/ with default config, projects, PR template, and skills
bitrail init [--force] [--home <dir>]

# After updating bitrail: refresh its own skills (skills/phases, skills/intent), keeping <file>.bak
# of changed ones; config.yaml, projects.yaml and your global/stack/project skills are untouched
bitrail init --upgrade [--home <dir>]

# Analyze a registered project (read-only) and generate AGENTS.md + .bitrail/
bitrail init-repo [--home <dir>] [--agent <name>] [--force] <project>

# Run deterministic pre-flight only (< 500 ms, 0 tokens); --impact adds the impact map
# and per-area memory exactly as a run computes them (01-impact.md)
bitrail preflight [--home <dir>] [--impact] "<prompt with @project>"

# Run the full headless FSM (Phases 1-8); --plan-only stops after Spec, --out-spec exports 05-spec.md
bitrail run [--home <dir>] [--agent <name>] [--profile inspect|fast|standard|strict] \
  [--intent-mode direct|compile|deep] [--plan-only] [--out-spec <file>] [--allow-legacy-fast] \
  [--auto-approve] [--strategy commit_push_pr|commit_push|commit_only|discard] "<prompt with @project>"

# Zero-Config: run directly inside any Git repository without @project or projects.yaml pre-registration
bitrail run "fix bug"
bitrail run --plan-only --out-spec ./spec.md "fix bug"

# Resume an interrupted, failed, cancelled, or escalated run
bitrail resume [--home <dir>] [--agent <name>] [--auto-approve] \
  [--strategy <strategy>] [--instructions <text>] <run_id>

# Document one area of a (legacy) repository into .bitrail/areas/<area>.md (loaded only when a demand touches it)
bitrail map [--home <dir>] [--agent <name>] [--paths <glob>]... [--hint <text>] [--force] @<project> <area>

# Post-delivery adjustment of a DONE run (same branch/PR, or new branch if merged)
bitrail followup [--home <dir>] [--agent <name>] [--profile fast|standard|strict] \
  [--attach <file>]... [--auto-approve] [--strategy <strategy>] <run_id> "<what failed / what to adjust>"

# Offline telemetry and passive benchmark metrics (0 tokens)
bitrail stats [--home <dir>] [run_id]
bitrail bench report [--home <dir>] [--json]

# Experimental read-only Intent Compiler (outputs an Engineering Brief without starting a run)
bitrail intent [--home <dir>] [--agent <name>] [--effort low|medium|high] [--out <file>] "<request>"
```

---

## Supported CLI Agents

BitRail wraps locally installed agent CLIs without bundling any LLM SDK. Default role mappings in `~/.bitrail/config.yaml`:

| Agent (`config.yaml`) | `orchestrator` | `executor` |
| --- | --- | --- |
| `claude` | `opus` | `sonnet` |
| `agy` | `gemini-4-neon-medium` | `gemini-4-hydrogen-medium` |
| `codex` | `gpt-astra` | `sol` |

---

## Workspace & Memory Layout

- **Global workspace (`~/.bitrail/`):**
  - `config.yaml` — active agent, model routing, budgets, timeouts, and delivery settings (`gh`, `tea`, `auto`, or `none`)
  - `projects.yaml` — `@project` registry, paths, `key_files`, `checks`, `scope_exempt`, and worktree links
  - `skills/` — 4-layer skill composition (`global -> stack -> project -> phase`)
  - `worktrees/<run_id>/<project>/` — isolated execution worktrees
  - `runs/YYYY-MM-DD_NN-<slug>/` — persisted run artifacts and `usage-ledger.jsonl`
- **Repository memory & manifest (`.bitrail/`):**
  - `.bitrail/project.yaml` — shareable repository manifest (`stack`, `maturity`, `checks`, `scope_exempt`, `high_risk_globs`, `characterization_policy`; merged as `auto-detected < .bitrail/project.yaml < ~/.bitrail/projects.yaml`)
  - `AGENTS.md` (<= 80 lines), `.bitrail/context.md` (<= 200), `.bitrail/rules.md` (<= 150), `.bitrail/decisions.md` (<= 200), `.bitrail/areas/*.md` (<= 120), and `.bitrail/specs/INDEX.md` (max 50 active rows, older archived to `ARCHIVE.md`)

---

## Repository Structure

```text
cmd/bitrail/           CLI entrypoint (tui, init, preflight, run, resume, followup, map, init-repo, stats, bench, intent)
internal/config/       Loading, validation, auto-detection, .bitrail/project.yaml manifest, and atomic writes
internal/contracts/    JSON contracts (A-G), <<<BITRAIL_JSON_START>>> extractor, schema parity, and spec rendering
internal/skills/       4-layer skill composer
internal/preflight/    @project parser, deterministic context collector (0 tokens), and impact map
internal/store/        Atomic persistence for ~/.bitrail/runs/ (temp file + rename)
internal/agents/       AgentRunner, isolated CLI drivers (claude, agy, codex), process-group isolation, streaming
internal/gitops/       git worktree, Diff Scope Guard, branches, atomic commits, push, gh/tea PR creation
internal/orchestrator/ Deterministic FSM (Phases 1-8), ceremony tiers, circuit breakers, InitRepo, and Budget Guard
internal/tui/          Bubble Tea UI decoupled from the orchestrator via typed channels
templates/             Embedded templates (//go:embed) for bitrail init
evals/                 Deterministic evaluation fixtures and rubrics (evals/phases/, evals/intent/)
```

---

## Development & Verification

```bash
go vet ./...
go test -race ./...
go build ./cmd/bitrail
```

For architectural details, invariants, and ADRs, see [.bitrail/context.md](.bitrail/context.md), [.bitrail/rules.md](.bitrail/rules.md), [.bitrail/decisions.md](.bitrail/decisions.md), and [MILESTONES.md](MILESTONES.md).
