# Project Guidelines

> Run `/br-init` (or ask the agent to run `br-init`) to populate this file automatically from real repository manifests.

## Verification Commands (Prefer Targeted First)
- Targeted test: `<fill via br-init>`
- Targeted lint: `<fill via br-init>`

## Proportional Workflow
- **Trivial changes (1-2 files, logs, copy, small fix):** Edit directly and run targeted verification. Do NOT run spec ceremony.
- **Complex / multi-module / legacy changes:** Read `.bitrail/` memory below and use `br-spec`, `br-impact`, `br-critic`, and `br-ship` on demand.

## Architectural Memory (`.bitrail/`)
- `.bitrail/context.md` — architecture, entrypoints, module boundaries
- `.bitrail/rules.md` — invariants, test quirks, toolchain noise to revert
- `.bitrail/decisions.md` — active architectural decisions (ADRs)
- `.bitrail/areas/*.md` — read matching area files before editing legacy domains
