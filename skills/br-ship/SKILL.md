---
name: br-ship
description: >-
  Clean dirty toolchain noise (such as Flutter local.properties or Generated.xcconfig), optionally record
  new legacy landmines within memory line budgets, and package a standardized QA-ready Pull Request
  (Objective, Done When, QA Scenarios, Edge Cases, Risks). Use when the user invokes /br-ship, br-ship,
  or asks to clean up, commit, push, or open/generate a PR.
---

# BitRail Hygiene & QA-Ready Delivery (`br-ship`)

Deliver clean Git commits and high-clarity QA Pull Requests without leaking dirty toolchain files or bloating repository memory.

## Step 1: Working Tree & Toolchain Hygiene
1. Run `git status --short` and `git diff --stat`.
2. Check modified/untracked files against `.bitrail/rules.md` (`Toolchain Hygiene`) and common SDK noise:
   - Flutter/Dart: `android/local.properties`, `ios/Flutter/Generated.xcconfig`, `ios/Flutter/flutter_export_environment.sh`, `.flutter-plugins`, `.flutter-plugins-dependencies`
   - General: `.DS_Store`, `Thumbs.db`, local `.env.*`, temporary debug logs, `.bitrail/specs/active/*`
3. Revert auto-mutated tracked toolchain files (`git checkout -- <file>`) and ensure temporary scratch files (like `.bitrail/specs/active/<slug>.md`, unless the repo explicitly tracks specs) are removed or unstaged so the commit contains **100% intentional changes**.

## Step 2: Optional Legacy Landmine Capture (Anti-Bloat)
- Only if a **non-obvious legacy trap or hidden coupling** was discovered during this task:
  - Append a single terse `- **Gatilho:** ... -> **Efeito:** ... -> **Verificar:** ...` line to the matching `.bitrail/areas/<area>.md` (or `.bitrail/rules.md`).
  - Run `python "<this_skill_dir>/../br-init/scripts/check_memory.py"` to confirm line budgets stay green.
- Skip memory edits completely for routine tasks (zero unnecessary doc churn).

## Step 3: Package QA-Ready PR (or Commit Summary)
Read [references/pr-template.md](./references/pr-template.md) and assemble the delivery using the active Spec (if used) plus the actual `git diff`:

- **If the user wants only the PR text / local commit:** Create atomic Conventional Commit(s) if requested and output the rendered Markdown PR description ready to copy.
- **If the user asks to push & open a PR:**
  1. Confirm branch (create `<type>/<slug>` if still on default branch `main`/`master`/`develop`).
  2. Stage only intentional files (`git add <files>` — never blind `git add -A`), commit, and `git push -u origin <branch>`.
  3. Detect remote host from `git remote get-url origin`: use `gh pr create` for GitHub or `tea pr create` for Gitea (falling back to printing the ready-to-paste PR Markdown if neither CLI is authenticated).
