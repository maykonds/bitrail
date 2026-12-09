---
name: br-spec
description: >-
  On-demand proportional Spec-Driven workflow (Discovery + surgical Markdown Spec with Legacy Impact,
  Edge Cases, QA Scenarios, and Done When) BEFORE coding medium, complex, or legacy tasks. Use when the
  user invokes /br-spec, br-spec, or asks for a spec/specification before implementing a feature or refactor.
---

# BitRail Proportional Spec-Driven Workflow (`br-spec`)

Align on contracts, hidden legacy coupling, edge cases, and verifiable acceptance criteria **before** writing code — without locking execution into rigid gates that break on messy real-world environments.

> **Proportionality Check:** If the user asked for a trivial 1-2 line change (e.g., adding a log print or fixing a typo) and did NOT explicitly ask for a spec, skip ceremony and just do the task directly.

## Step 1: Context & Legacy Impact (Read-Only)
1. Read `AGENTS.md`, `.bitrail/context.md`, and `.bitrail/rules.md` if they exist.
2. Identify the candidate files/symbols and run the deterministic impact map:
   ```bash
   python "<this_skill_dir>/../br-impact/scripts/impact.py" <candidate_files> --symbol <KeySymbol>
   ```
3. Read ONLY the `.bitrail/areas/*.md` files matched by the impact map (progressive disclosure).

## Step 2: Proportional Discovery (Ask Only What Code Cannot Answer)
- Verify facts directly in the codebase instead of asking the user questions answerable via `grep`/read.
- **If requirements and contracts are clear:** State verified assumptions briefly and proceed straight to Step 3 (0 questions).
- **If genuine product/contract ambiguity exists:** Ask **at most 3 to 5 concise questions** (with recommended defaults) and wait for the user's answer before writing the Spec.
- **Legacy slicing:** If a legacy change spans > 8 files or > 2 unrelated domains, propose splitting into safe incremental slices (`Slice 1` now, remainder in `Non-Goals`).

## Step 3: Draft Lean Spec & Request Approval
Read [references/spec-template.md](./references/spec-template.md) and write the Spec to `.bitrail/specs/active/<slug>.md`.
- Keep **Verification Commands focused** (target the specific test files/packages affected rather than assuming an entire legacy test suite is healthy).
- Treat **Planned Files as a surgical compass, not a brittle lock**: during implementation, if compilation or an external caller requires touching an adjacent file, adapt transparently and note the deviation.
- Ask the user concisely: *"Spec salva em `.bitrail/specs/active/<slug>.md`. Aprova para implementar ou quer ajustar algum ponto?"*

## Step 4: Flexible Implementation (After User Approval)
1. Implement the approved Spec cleanly in the current session.
2. Run the **focused verification commands** from the Spec.
   - If a test fails due to your change, fix it naturally.
   - If an unrelated legacy test or missing local env blocks a check, report it clearly instead of stalling.
   - If the toolchain mutates noise files (e.g., Flutter modifying `android/local.properties` or `Generated.xcconfig`), revert those noise files (`git checkout -- <noise_file>`).
3. Remind the user they can run `br-critic` for a Blind Critic review and `br-ship` to package the QA-ready PR.
