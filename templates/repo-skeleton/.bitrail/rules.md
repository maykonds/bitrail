# Project Rules & Toolchain Hygiene

> Run `br-init` to populate invariants, targeted test strategy, and toolchain noise files (budget: <= 120 lines).

## Invariants
- Preserve public contracts unless explicitly specified.

## Toolchain Hygiene (Never Commit)
- Revert unintended SDK/build mutations before committing (e.g., `android/local.properties`, `ios/Flutter/Generated.xcconfig`).
