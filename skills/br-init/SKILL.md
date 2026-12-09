---
name: br-init
description: >-
  Bootstrap or update lean repository architectural memory (AGENTS.md, CLAUDE.md, .bitrail/context.md,
  .bitrail/rules.md, .bitrail/decisions.md) or document a legacy area (.bitrail/areas/<area>.md) with
  strict line budgets. Use when the user invokes /br-init, br-init, or asks to map a repo or legacy area.
---

# BitRail Memory Bootstrap & Area Mapping (`br-init`)

Maintain high-signal, zero-bloat architectural memory inside the repository so agents start every session knowing real commands, boundaries, and legacy traps.

## Mode Selection
- **Repo Bootstrap** (default): Creates or refreshes `AGENTS.md`, `CLAUDE.md`, and `.bitrail/{context,rules,decisions}.md`.
- **Area Landmine Map** (`br-init area <name>`): Creates or updates `.bitrail/areas/<name>.md` for progressive disclosure.

Read [references/memory-templates.md](./references/memory-templates.md) before writing files.

## Step 1: Evidence Inspection (Optional Strong-Model Burst on Large/Legacy Repos)
1. For large or complex legacy repositories, delegate read-only codebase synthesis to `bitrail-architect` (`opus` in Claude) or `invoke_subagent(TypeName="research", Model="pro")` (in `agy`) so subtle coupling is captured accurately; for small repos, inspect directly.
2. Inspect real manifests, CI scripts, **targeted single-file/module verification commands**, and **auto-mutated toolchain noise files** (e.g., Flutter's `android/local.properties`, `ios/Flutter/Generated.xcconfig`). Never invent commands.

## Step 2A: Write Repo Baseline (Repo Bootstrap Mode)
Respect strict line ceilings:
- `AGENTS.md` (**<= 60 lines**): Summary, targeted & full verification commands, proportional workflow rule, and `.bitrail/` links.
- `CLAUDE.md` (**1 line**): `@AGENTS.md` (preserve existing custom `CLAUDE.md` if present, prepending `@AGENTS.md`).
- `.bitrail/context.md` (**<= 160 lines**): Modules, entrypoints, integrations, data/state boundaries.
- `.bitrail/rules.md` (**<= 120 lines**): Hard invariants, targeted test strategy, and `Toolchain Hygiene` noise files to revert.
- `.bitrail/decisions.md` (**<= 150 lines**): Active ADRs (`Context -> Decision -> Consequence`).

## Step 2B: Write Area Landmine File (Area Mode)
1. Run `python "<this_skill_dir>/../br-impact/scripts/impact.py" <area_glob>` to extract co-change pairs, hotspots, and callers.
2. Write `.bitrail/areas/<area>.md` (**<= 100 lines**) with YAML frontmatter `paths:` and `## Armadilhas` (`- **Gatilho:** ... -> **Efeito:** ... -> **Verificar:** ...`).

## Step 3: Enforce Line Budgets (Mandatory)
```bash
python "<this_skill_dir>/scripts/check_memory.py" --strict
```
Trim any file over budget before finishing.
