---
name: br-spec
description: >-
  On-demand proportional Spec-Driven workflow with automatic Dual-Model Routing: delegates Discovery and
  Spec architecture to a Strong read-only subagent (opus / pro), then implements flexibly on the Fast
  session model. Use when the user invokes /br-spec, br-spec, or asks for a spec before coding.
---

# BitRail Proportional Spec-Driven Workflow (`br-spec`)

Align on contracts, hidden legacy coupling, edge cases, and verifiable acceptance criteria **before** coding — automatically bursting to a **Strong Architect model** for design while keeping implementation fast in the main session.

> **Proportionality Check:** For trivial 1-2 line changes (e.g., adding a log print) where the user did NOT explicitly ask for a spec, skip ceremony and edit directly.

## Step 1: Deterministic Legacy Impact (0 Tokens)
Identify candidate files/symbols and run:
```bash
python "<this_skill_dir>/../br-impact/scripts/impact.py" <candidate_files> --symbol <KeySymbol>
```

## Step 2: Automatic Burst to Strong Architect Subagent (Read-Only)
Read [references/spec-template.md](./references/spec-template.md), then delegate Discovery & Spec synthesis to a **Strong-model read-only subagent** (passing user demand, `impact.py` output, `.bitrail/` memory paths, and `spec-template.md`):
- **In Claude Code (`claude`):** Invoke `Agent` / `Task` tool with `subagent_type: "bitrail-architect"` (runs pinned on `model: opus`; fallback: `Explore`).
- **In Antigravity (`agy`):** Call `invoke_subagent` with `TypeName: "research"`, `Role: "Spec Architect"`, and **`Model: "pro"`**.
- **In OpenAI Codex (`codex`):** Delegate to a read-only planning subagent if available, or perform deep read-only analysis directly.

If the architect returns `NEEDS_CLARIFICATION` (<= 3-5 genuine product/contract questions), ask the user concisely and re-invoke (or finalize) once answered.

## Step 3: Save Spec & Request Approval
Write the Spec to `.bitrail/specs/active/<slug>.md` (keep verification commands **targeted** to affected tests/files, and treat planned files as a surgical compass rather than a brittle lock).
Ask concisely: *"Spec salva em `.bitrail/specs/active/<slug>.md`. Aprova para implementar ou quer ajustar algum ponto?"*

## Step 4: Fast Flexible Implementation (Main Session)
1. Once approved, implement directly in the **current (fast) session** — no heavy subagent overhead for file edits.
2. Run **focused verification commands** from the Spec; fix real regressions naturally, report unrelated broken legacy env issues clearly, and revert any SDK noise (`git checkout -- android/local.properties`, etc.).
3. Mention `br-critic` (Blind Critic on Strong model) and `br-ship` (QA-ready PR) when ready.
