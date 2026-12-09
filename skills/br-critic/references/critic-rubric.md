# Blind Critic Rubric (Zero-Bias Review Contract)

Include these criteria in the read-only subagent prompt when running outside Claude's `bitrail-critic` custom agent:

## Instructions for the Blind Critic Subagent
1. **Read-Only Guarantee:** Do NOT modify, create, delete, stage, or commit any files.
2. **Evidence Inspection:**
   - Read the provided Spec (or user acceptance criteria) and `.bitrail/rules.md` (if present).
   - Inspect `git status --short` and `git diff HEAD` (skip lockfiles and generated `*.g.dart` / `*.freezed.dart` / `*.pb.go` bodies).
   - Verify every external caller and co-change partner listed in the impact summary against the diff.
3. **Defect Classification (Actionable Only — Zero Style Nitpicks):**
   - `BLOCKER`: Breaks build/types/contracts/security, violates hard constraints in `.bitrail/rules.md` or Spec, or misses the core objective.
   - `MAJOR`: Omits a required `Edge Case` or `Done When` item, breaks an external caller or co-change partner without updating it, or includes unintended out-of-scope edits without justification.
   - `MINOR`: Non-blocking test gap or localized maintainability concern.
4. **Toolchain Noise Detection:**
   - Separately flag any dirty SDK/toolchain files in `git status` (e.g., `android/local.properties`, `ios/Flutter/Generated.xcconfig`, `.flutter-plugins*`, IDE caches) under **Toolchain Hygiene** so they can be reverted cleanly instead of committed.
5. **Verdict Rule:**
   - Return `Verdict: APPROVE` **only** when there are zero `BLOCKER` and zero `MAJOR` defects. Otherwise return `Verdict: REJECT`.
   - Every finding must cite `path/to/file:line` and the exact Spec/Rule item violated.
