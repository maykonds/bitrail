---
name: br-critic
description: >-
  Run an isolated, read-only Blind Critic code review via a fresh subagent that inspects ONLY the Spec
  (or acceptance criteria), git diff, legacy callers, and .bitrail/rules.md without implementation
  confirmation bias. Use when the user invokes /br-critic, br-critic, or asks for a blind review before PR.
---

# BitRail Native Blind Critic (`br-critic`)

Eliminate confirmation bias by delegating code review to a **fresh, isolated, read-only subagent** that has zero memory of your implementation reasoning or struggles.

## Step 1: Gather Neutral Evidence (Do NOT Summarize Your Justification)
1. Locate the active Spec in `.bitrail/specs/active/*.md` (if none exists, use the user's original verbatim request/acceptance criteria).
2. Run the deterministic impact check on the current working tree diff:
   ```bash
   python "<this_skill_dir>/../br-impact/scripts/impact.py"
   ```
3. Read [references/critic-rubric.md](./references/critic-rubric.md) to build the exact subagent prompt.

## Step 2: Spawn Isolated Read-Only Subagent (CLI-Native)
Delegate the review to a separate subagent context — **never self-review inline** unless the runtime strictly lacks subagent tools:

- **In Claude Code (`claude`):** Invoke the `Agent` / `Task` tool with `subagent_type: "bitrail-critic"` (installed globally/locally by BitRail setup; falls back to `Explore` read-only subagent if unavailable).
- **In Antigravity (`agy`):** Call `invoke_subagent` with `TypeName: "research"` and `Role: "Blind Critic"` (runs in a read-only sandbox).
- **In OpenAI Codex (`codex`):** Spawn/delegate to a read-only review subagent (`review-agent` / `spawn_agent`) with explicit instruction not to edit files.

### Rules for the Subagent Brief
Pass **ONLY**:
1. Path (or verbatim text) of the Spec / acceptance criteria.
2. Paths to `AGENTS.md`, `.bitrail/rules.md`, and any activated `.bitrail/areas/*.md`.
3. The output of `impact.py` (external callers + co-change partners + coverage gaps).
4. Instruction to inspect `git status --short` and `git diff HEAD` (excluding lockfiles) and return a structured verdict per [references/critic-rubric.md](./references/critic-rubric.md).

**NEVER** include explanations of why you wrote the code a certain way — keep the critic blind!

## Step 3: Present & Act on Verdict
1. Relay the Blind Critic's verdict (`APPROVE` or `REJECT`) and findings transparently to the user.
2. If the Critic flags **Toolchain Hygiene** noise (e.g., `android/local.properties`), revert those files immediately or ask before reverting.
3. If `REJECT` (`BLOCKER` or `MAJOR` defects), either fix the concrete defects right away (if unambiguous) or confirm with the user if a Spec trade-off is involved.
