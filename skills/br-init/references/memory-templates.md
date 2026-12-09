# BitRail Lean Memory Templates & Stack Quirks

Keep every line factual, terse, and verified against the codebase. Zero generic coding advice.

## 1. `AGENTS.md` Template (<= 60 lines)

```markdown
# <Project Name>

<1-2 sentence factual summary: stack, runtime version, core purpose>.

## Verification Commands (Prefer Targeted First)
- Targeted test: `<e.g. flutter test test/<module>/<file>_test.dart>`
- Targeted lint: `<e.g. dart analyze lib/<changed_file>.dart>`
- Full check (when requested): `<e.g. dart analyze && flutter test>`

## Proportional Workflow
- **Trivial changes (1-2 files, logs, copy, simple bugfix):** Edit directly and run targeted verification. Do NOT run spec ceremony.
- **Complex / multi-module / legacy changes:** Read `.bitrail/` memory below; use `br-spec`, `br-impact`, `br-critic`, and `br-ship` on demand.

## Architectural Memory (`.bitrail/`)
- `.bitrail/context.md` — architecture, entrypoints, module boundaries
- `.bitrail/rules.md` — invariants, test quirks, toolchain noise to revert
- `.bitrail/decisions.md` — active architectural decisions (ADRs)
- `.bitrail/areas/*.md` — read matching area files before editing legacy domains
```

## 2. `.bitrail/rules.md` Stack Checklist (<= 120 lines)

Include a `## Toolchain Hygiene (Never Commit)` section tailored to the detected stack:
- **Flutter / Dart:** `android/local.properties`, `ios/Flutter/Generated.xcconfig`, `ios/Flutter/flutter_export_environment.sh`, `.flutter-plugins`, `.flutter-plugins-dependencies` (auto-mutated by `flutter pub get` / `flutter test`; revert with `git checkout -- <file>` before committing). Also note codegen commands (`build_runner`) if `*.g.dart` / `*.freezed.dart` exist.
- **PHP / Legacy (ZF1, Laravel, Composer):** Local config overrides, cache/tmp folders, targeted `phpunit <path>` vs broken integration suites requiring DB/VPN.
- **Go / TypeScript / C:** Generated protobuf/mock files, build artifacts, targeted package test commands (`go test ./pkg/...`, `npx vitest run <file>`).

## 3. `.bitrail/areas/<area>.md` Template (<= 100 lines)

```markdown
---
paths:
  - "lib/billing/**"
  - "lib/shared/tax_*"
---
# Área: Billing

## Propósito & Fluxo Crítico
- <Entrypoints, state mutations, persistence/API contracts>.

## Armadilhas
- **Gatilho:** Alterar cálculo em `InvoiceCalculator` -> **Efeito:** Quebra conciliação offline em `SyncWorker` (co-change histórico) -> **Verificar:** `test/sync/sync_worker_test.dart`.
```
