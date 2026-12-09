---
name: br-impact
description: >-
  Compute a fast, deterministic Git legacy impact map (0 LLM tokens): historical co-change coupling,
  90-day churn hotspots, external symbol callers, unit-test coverage gaps, and matching .bitrail/areas/*.md
  landmine files. Use when the user invokes /br-impact, br-impact, or before modifying coupled/legacy code.
---

# BitRail Legacy Impact Map (`br-impact`)

Uncover hidden coupling in legacy or multi-module codebases using Git history and symbol search before or after making edits.

## Step 1: Run Deterministic Impact Script
Run [scripts/impact.py](./scripts/impact.py) from the target repository:

- **Before editing (planning/specifying target files or symbols):**
  ```bash
  python "<this_skill_dir>/scripts/impact.py" <file_or_glob_1> [file_or_glob_2] --symbol <ClassOrFuncName>
  ```
- **After editing (inspecting impact of current working tree diff):**
  ```bash
  python "<this_skill_dir>/scripts/impact.py"
  ```

### Pure-Git Fallback (only if `python` is unavailable)
1. Co-change: `git log -n 200 --name-only --pretty=format: -- <target_file>` (count most frequent co-modified files).
2. External callers: `git grep -n -I -w <SymbolName>`.
3. Area memory: check `.bitrail/areas/*.md` frontmatter `paths:`.

## Step 2: Load Activated Area Memory
If the output lists **Activated Area Memory** (`.bitrail/areas/<area>.md`), read those specific files immediately and honor every entry under `## Armadilhas`.

## Step 3: Actionable Summary
Present a concise summary (<= 15 lines) highlighting only actionable risks:
1. **Hidden Co-Change Coupling**: partner files that historically change with the target and whether they need updates.
2. **External Callers**: callers outside the target module affected by signature, nullability, or behavior changes.
3. **Coverage & Landmines**: whether target files lack unit tests (requiring extra care or a focused characterization test) and any triggered `.bitrail/areas/*.md` traps.
