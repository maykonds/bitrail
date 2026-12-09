---
name: br-init
description: >-
  Bootstrap or update lean repository architectural memory (AGENTS.md, CLAUDE.md, .bitrail/context.md,
  .bitrail/rules.md, .bitrail/decisions.md) or document a legacy area (.bitrail/areas/<area>.md) with
  strict line-count budgets. Use when the user invokes /br-init, br-init, asks to initialize BitRail
  memory in a repo, or asks to map landmines/armadilhas of a specific legacy module/area.
---

# BitRail Memory Bootstrap & Area Mapping (`br-init`)

Maintain high-signal, zero-bloat architectural memory inside the repository so agents start every session knowing real commands, boundaries, and legacy traps.

## Mode Selection
- **Repo Bootstrap** (default when invoked without an area name): Creates or refreshes `AGENTS.md`, `CLAUDE.md`, and `.bitrail/{context,rules,decisions}.md`.
- **Area Landmine Map** (when invoked as `br-init area <name>` or asked to map a module/domain): Creates or updates `.bitrail/areas/<name>.md` for progressive disclosure.

Read [references/memory-templates.md](./references/memory-templates.md) before writing or updating files.

## Step 1: Evidence-Only Inspection (Read-Only First)
1. Inspect real manifests (`pubspec.yaml`, `composer.json`, `go.mod`, `package.json`, `CMakeLists.txt`, `Makefile`), CI workflows, and top-level directories. Never invent commands or folders.
2. Identify **targeted verification commands** (how to lint/test a *single* changed file or module instead of forcing slow/flaky global suites, e.g. `flutter test test/path/foo_test.dart`).
3. Identify **toolchain noise files** that get mutated automatically by local builds/SDKs (e.g., Flutter's `android/local.properties`, `ios/Flutter/Generated.xcconfig`, `.flutter-plugins*`) so `.bitrail/rules.md` marks them for auto-revert before commits.

## Step 2A: Write Repo Baseline (Repo Bootstrap Mode)
Respect strict line ceilings (anti-context-bloat):
- `AGENTS.md` (**<= 60 lines**): One-paragraph overview, exact targeted & global verification commands, proportional workflow note (no spec ceremony for 1-2 file trivial tasks), and pointers to `.bitrail/`.
- `CLAUDE.md` (**1 line**): `@AGENTS.md` (create only if `CLAUDE.md` does not already exist; if an existing custom `CLAUDE.md` exists, preserve it and link `@AGENTS.md` at top).
- `.bitrail/context.md` (**<= 160 lines**): Modules/packages, entrypoints, external integrations, data/state boundaries.
- `.bitrail/rules.md` (**<= 120 lines**): Hard architectural invariants, targeted test strategy, and toolchain noise files to revert/ignore.
- `.bitrail/decisions.md` (**<= 150 lines**): Active ADRs only (concise `Context -> Decision -> Consequence`).

## Step 2B: Write Area Landmine File (Area Mode)
1. Run `python` on [../br-impact/scripts/impact.py](../br-impact/scripts/impact.py) passing the target directory/glob to gather historical co-change pairs, hotspots, and callers.
2. Write `.bitrail/areas/<area>.md` (**<= 100 lines**) with YAML frontmatter `paths:` (globs) and a mandatory `## Armadilhas` section using `- **Gatilho:** <change> -> **Efeito:** <hidden side-effect> -> **Verificar:** <file or test>`.

## Step 3: Enforce Line Budgets (Mandatory)
Run the budget validator:
```bash
python "<this_skill_dir>/scripts/check_memory.py" --strict
```
(If `python` is unavailable, verify line counts manually with `wc -l` or PowerShell `(Get-Content <file>).Count`). Trim any file exceeding its ceiling before finishing.
