---
name: br-critic
description: >-
  Run an isolated, read-only Blind Critic code review via a Strong-model subagent (opus / pro) that
  inspects ONLY the Spec (or acceptance criteria), git diff, legacy callers, and .bitrail/rules.md
  without confirmation bias. Use when the user invokes /br-critic, br-critic, or asks for a blind review.
---

# BitRail Native Blind Critic (`br-critic`)

Eliminate confirmation bias and maximize defect detection by delegating review to a **fresh, isolated, Strong-model read-only subagent** with zero memory of your implementation chat.

## Step 1: Gather Neutral Evidence (Zero Justification)
1. Locate `.bitrail/specs/active/*.md` (or use the user's original verbatim acceptance criteria if no Spec was used).
2. Run deterministic diff impact:
   ```bash
   python "<this_skill_dir>/../br-impact/scripts/impact.py"
   ```
3. Read [references/critic-rubric.md](./references/critic-rubric.md).

## Step 2: Spawn Strong-Model Read-Only Subagent
Delegate the audit — **never self-review inline** unless the runtime has no subagent tool:
- **In Claude Code (`claude`):** Invoke `Agent` / `Task` tool with `subagent_type: "bitrail-critic"` (runs pinned on **`model: opus`**).
- **In Antigravity (`agy`):** Call `invoke_subagent` with `TypeName: "research"`, `Role: "Blind Critic"`, and **`Model: "pro"`**.
- **In OpenAI Codex (`codex`):** Spawn/delegate to a read-only `review-agent` subagent.

### Strict Blind Brief (Pass ONLY These)
1. Path (or verbatim text) of the Spec / acceptance criteria.
2. Paths to `AGENTS.md`, `.bitrail/rules.md`, and activated `.bitrail/areas/*.md`.
3. Output of `impact.py` (external callers, co-change partners, coverage gaps).
4. Instruction to inspect `git status --short` and `git diff HEAD` (excluding lockfiles) and return a structured verdict per [references/critic-rubric.md](./references/critic-rubric.md). **Never pass explanations of your implementation choices.**

## Step 3: Present Verdict & Fix Concrete Defects
1. Relay `Verdict: APPROVE | REJECT` and all findings transparently.
2. Revert any flagged **Toolchain Hygiene** noise (e.g., `android/local.properties`).
3. Fix unambiguous `BLOCKER`/`MAJOR` defects directly in the fast main session (or confirm with the user on Spec trade-offs).
