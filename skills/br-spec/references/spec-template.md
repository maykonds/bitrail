# BitRail Spec Template (`.bitrail/specs/active/<slug>.md`)

Keep the Spec concise, concrete, and scannable (target <= 120 lines).

```markdown
# Spec: <Short Imperative Title>

- **Type:** `feat | fix | refactor | perf | chore`
- **Branch Slug:** `<type>/<kebab-slug>`

## 1. Objective & Non-Goals
- **Objective:** <Verifiable outcome in 1-3 sentences>
- **Non-Goals:**
  - <Explicitly out-of-scope items or deferred slices>

## 2. Contracts & Edge Cases
- **Interfaces / Signatures:** <Changed or new contracts, payloads, state transitions>
- **Edge Cases:**
  - <Null/empty/timeout/concurrency/backward-compatibility case -> expected behavior>

## 3. Legacy Impact & Landmines
- **External Callers Checked:** <Callers from `impact.py` / `git grep` and whether they stay compatible or are updated>
- **Co-Change / Area Traps:** <Historical co-change partners and `.bitrail/areas/*.md` rules honored>

## 4. Surgical Change Plan (Compass)
- `modify` `path/to/file.ext` — <exact surgical intent>
- `create` `path/to/file_test.ext` — <unit/characterization test>

## 5. Focused Verification & QA Scenarios
- **Focused Automated Checks:**
  - `<targeted lint/analyze command>`
  - `<targeted unit/characterization test command>`
- **QA Scenarios (for PR):**
  - **Flow:** <Step-by-step action> -> **Expected:** <Observable result>

## 6. Risks & Done When
- **Known Risks:** <1-3 concrete rollout/environment risks>
- **Done When:**
  - [ ] <Verifiable acceptance criterion 1>
  - [ ] <Verifiable acceptance criterion 2>
```
