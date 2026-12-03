# KODA — Knowledge-Oriented Dev Agent

> [!NOTE]
> **Early Development (`v0.0.1`):** KODA is currently under active development and refinement. Features, CLI flags, and configuration schemas may evolve between releases.

**KODA** is a spec-driven development orchestrator written in **Go** with an interactive terminal UI (`lazygit`/`lazydocker`-style via Bubble Tea) and a headless CLI. It coordinates local AI CLI agents (`claude`, `agy`, `codex`) in single-shot headless mode (`-p`), guiding every task through a deterministic finite state machine (FSM) with **disk-backed handoffs**, **`git worktree` isolation**, **Dual Gate verification (deterministic checks + Blind Critic)**, **living architectural memory (`.koda/`)**, and **deterministic Git/PR delivery (0 tokens)**.

> *"KODA is not designed to maximize the use of AI. It is designed to minimize the intelligence required to deliver correct software."*

---

## Why KODA?

- **Token efficiency & predictability:** Local Go pre-flight (`< 500 ms`, 0 tokens), single-shot `-p` invocations without bloated chat history, and deterministic Git/PR delivery (0 tokens).
- **No open-ended autonomous loops:** Strict circuit breakers (`max_fix_passes: 1`); persistent failures transition to `ESCALATED` for human review instead of burning tokens.
- **Safety & isolation by default:** Analysis phases (`Discovery`, `Spec`, `Blind Critic`, `Init-Repo`) run in `read-only` mode; code changes happen in an isolated `git worktree` per `@project`, guarded by a Diff Scope Guard and explicit human checkpoints.
- **Dual-Model Routing + Blind Critic:** A stronger `orchestrator` model plans, writes specs, reviews, and consolidates; a faster `executor` model implements. The *Blind Critic* evaluates only `05-spec.md`, `git diff`, and `06-gate1.json` to avoid confirmation bias.
- **Living architectural memory:** Target repositories maintain `.koda/{context,rules,decisions}.md` and `.koda/specs/INDEX.md` with progressive disclosure and a line-count Budget Guard.
- **Concurrent, auditable & resumable sessions:** Every run persists its full artifact trail atomically in `~/.koda/runs/YYYY-MM-DD_NN-<slug>/` and can be resumed from its last checkpoint.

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
go build -ldflags="-s -w" ./cmd/koda
```

### Initialize Global Workspace

```bash
koda init
```

`koda init` creates `~/.koda/` with default templates (`config.yaml`, `projects.yaml`, `repo-koda/PR_TEMPLATE.md`, and `skills/`).

---

## Quick Start

1. **Initialize KODA:**
   ```bash
   koda init
   ```
2. **Register a project:**
   Launch `koda`, focus `[2] Projects (@)` (press `2`), and press `a` to add a repository (or edit `~/.koda/projects.yaml` directly).
3. **Bootstrap repository memory (optional):**
   Analyze an existing project in read-only mode to generate `AGENTS.md` and `.koda/`:
   ```bash
   koda init-repo my-project
   ```
4. **Run a demand:**
   - **Interactive TUI:** Run `koda`, press `n`, type `@my-project <your task>`, and follow the checkpoints.
   - **Headless CLI:**
     ```bash
     koda run "@my-project fix webhook signature validation"
     ```

---

## Sessions & Workflow

### How Sessions Work

Each demand creates an isolated **run** identified by `YYYY-MM-DD_NN-<slug>`:

- **State & Artifacts:** Stored atomically in `~/.koda/runs/<run_id>/` (`meta.json`, `01-context.md` through `09-delivery.json`).
- **Isolated Worktree:** Edits run inside `~/.koda/worktrees/<run_id>/<project>/`, keeping your main working tree untouched until delivery.
- **Concurrency:** In the TUI, multiple sessions can run concurrently (`guardrails.max_concurrent_runs: 3` by default, up to `8`; extra demands are queued automatically).
- **Resuming Sessions:** Interrupted, failed, cancelled, or `ESCALATED` runs can be resumed from their last saved artifacts and worktree:
  - In the TUI: select the run in `[1] Demands` and press `r` (with optional instructions for the Executor).
  - In the CLI:
    ```bash
    koda resume <run_id>
    koda resume --instructions "focus on pkg/auth/token.go" <run_id>
    ```
- **Post-Delivery Follow-ups:** When testing a `DONE` delivery reveals a defect or needs a small adjustment, report it and KODA triages **only those items** against the delivered code (no new Discovery/Spec), commits on the same branch (the open PR updates) or on a new branch if it was already merged:
  - In the TUI: select the `DONE` run and press `f`.
  - In the CLI: `koda followup <run_id> "login returns 500 when the password is empty" --attach crash.log`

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
7. CONSOLIDATE (Orchestrator) ──────────► As-Built Spec + .koda/ + Budget Guard
   │
   ├─► AWAITING_DELIVERY_APPROVAL (Human: Git/PR strategy)
   ▼
8. DELIVERY (Go, 0 tokens) ─────────────► Branch, atomic commits, push & PR -> DONE
```

---

## Interactive TUI (`koda`)

Launch the TUI with `koda` or `koda tui`:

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
koda [--home <dir>]
koda tui [--home <dir>]

# Initialize ~/.koda/ with default config, projects, PR template, and skills
koda init [--force] [--home <dir>]

# After updating koda: refresh its own skills (skills/phases, skills/intent), keeping <file>.bak
# of changed ones; config.yaml, projects.yaml and your global/stack/project skills are untouched
koda init --upgrade [--home <dir>]

# Analyze a registered project (read-only) and generate AGENTS.md + .koda/
koda init-repo [--home <dir>] [--agent <name>] [--force] <project>

# Run deterministic pre-flight only (< 500 ms, 0 tokens); --impact adds the impact map
# and per-area memory exactly as a run computes them (01-impact.md)
koda preflight [--home <dir>] [--impact] "<prompt with @project>"

# Run the full headless FSM (Phases 1-8)
koda run [--home <dir>] [--agent <name>] [--profile inspect|fast|standard|strict] \
  [--intent-mode direct|compile|deep] [--auto-approve] \
  [--strategy commit_push_pr|commit_push|commit_only|discard] "<prompt with @project>"

# Resume an interrupted, failed, cancelled, or escalated run
koda resume [--home <dir>] [--agent <name>] [--auto-approve] \
  [--strategy <strategy>] [--instructions <text>] <run_id>

# Document one area of a (legacy) repository into .koda/areas/<area>.md (loaded only when a demand touches it)
koda map [--home <dir>] [--agent <name>] [--paths <glob>]... [--hint <text>] [--force] @<project> <area>

# Post-delivery adjustment of a DONE run (same branch/PR, or new branch if merged)
koda followup [--home <dir>] [--agent <name>] [--profile fast|standard|strict] \
  [--attach <file>]... [--auto-approve] [--strategy <strategy>] <run_id> "<what failed / what to adjust>"

# Offline telemetry and passive benchmark metrics (0 tokens)
koda stats [--home <dir>] [run_id]
koda bench report [--home <dir>] [--json]

# Experimental read-only Intent Compiler (outputs an Engineering Brief without starting a run)
koda intent [--home <dir>] [--agent <name>] [--effort low|medium|high] [--out <file>] "<request>"
```

---

## Supported CLI Agents

KODA wraps locally installed agent CLIs without bundling any LLM SDK. Default role mappings in `~/.koda/config.yaml`:

| Agent (`config.yaml`) | `orchestrator` | `executor` |
| --- | --- | --- |
| `claude` | `opus` | `sonnet` |
| `agy` | `gemini-4-neon-medium` | `gemini-4-hydrogen-medium` |
| `codex` | `gpt-astra` | `sol` |

---

## Workspace & Memory Layout

- **Global workspace (`~/.koda/`):**
  - `config.yaml` — active agent, model routing, budgets, timeouts, and delivery settings (`gh`, `tea`, `auto`, or `none`)
  - `projects.yaml` — `@project` registry, paths, `key_files`, `checks`, `scope_exempt`, and worktree links
  - `skills/` — 4-layer skill composition (`global -> stack -> project -> phase`)
  - `worktrees/<run_id>/<project>/` — isolated execution worktrees
  - `runs/YYYY-MM-DD_NN-<slug>/` — persisted run artifacts and `usage-ledger.jsonl`
- **Repository memory (`.koda/`):**
  - `AGENTS.md` (<= 80 lines), `.koda/context.md` (<= 200), `.koda/rules.md` (<= 150), `.koda/decisions.md` (<= 200), and `.koda/specs/INDEX.md`

---

## Repository Structure

```text
cmd/koda/              CLI entrypoint (tui, init, preflight, run, resume, init-repo, stats, bench, intent)
internal/config/       Loading, validation, and atomic writes for config.yaml and projects.yaml
internal/contracts/    JSON contracts (A-F), <<<KODA_JSON_START>>> extractor, and spec rendering
internal/skills/       4-layer skill composer
internal/preflight/    @project parser and deterministic context collector (0 tokens)
internal/store/        Atomic persistence for ~/.koda/runs/ (temp file + rename)
internal/agents/       AgentRunner, CLI adapters (claude, agy, codex), process-group isolation, streaming
internal/gitops/       git worktree, Diff Scope Guard, branches, atomic commits, push, gh/tea PR creation
internal/orchestrator/ Deterministic FSM (Phases 1-8), circuit breakers, InitRepo, and Budget Guard
internal/tui/          Bubble Tea UI decoupled from the orchestrator via typed channels
templates/             Embedded templates (//go:embed) for koda init
```

---

## Development & Verification

```bash
go vet ./...
go test -race ./...
go build ./cmd/koda
```

For architectural details, invariants, and ADRs, see [.koda/context.md](.koda/context.md), [.koda/rules.md](.koda/rules.md), [.koda/decisions.md](.koda/decisions.md), and [MILESTONES.md](MILESTONES.md).
