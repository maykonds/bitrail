#!/usr/bin/env bash
# BitRail v2 (Agent-Native Kit) Auto-Setup for Claude Code, Antigravity (agy), and OpenAI Codex.
set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SKILLS_SRC="$KIT_ROOT/skills"
CLAUDE_CRITIC_SRC="$KIT_ROOT/agents/claude/bitrail-critic.md"
SKELETON_DIR="$KIT_ROOT/templates/repo-skeleton"
SKILLS=("br-init" "br-impact" "br-spec" "br-critic" "br-ship")

USE_LINK=0
PROJECT_DIR=""
MEMORY_ONLY=0
AGENTS_CSV=""
FORCE=0
UNINSTALL=0
DOCTOR=0

usage() {
  cat <<EOF
Usage: ./setup.sh [options]

Options:
  --link               Symlink skills directly to this repo (git pull updates live)
  --project <dir>      Bootstrap a team repository (.agents/skills, .claude/, AGENTS.md, .bitrail/)
  --memory-only        With --project, create only AGENTS.md + .bitrail/ skeleton (no repo skill copies)
  --agents <csv>       Comma-separated targets: claude,agy,codex (default: auto-detect)
  --force              With --project, overwrite existing memory skeleton files
  --uninstall          Cleanly remove all br-* skills and bitrail-critic subagent
  --doctor             Diagnose detected CLIs and installed br-* skills
  -h, --help           Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --link) USE_LINK=1; shift ;;
    --project) PROJECT_DIR="$2"; shift 2 ;;
    --memory-only) MEMORY_ONLY=1; shift ;;
    --agents) AGENTS_CSV="$2"; shift 2 ;;
    --force) FORCE=1; shift ;;
    --uninstall) UNINSTALL=1; shift ;;
    --doctor) DOCTOR=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage; exit 1 ;;
  esac
done

CODEX_BASE="${CODEX_HOME:-$HOME/.codex}"

skills_dir_for() {
  case "$1" in
    claude) echo "$HOME/.claude/skills" ;;
    agy)    echo "$HOME/.gemini/config/skills" ;;
    codex)  echo "$CODEX_BASE/skills" ;;
    *) echo "Unknown agent: $1" >&2; exit 1 ;;
  esac
}

config_dir_for() {
  case "$1" in
    claude) echo "$HOME/.claude" ;;
    agy)    echo "$HOME/.gemini" ;;
    codex)  echo "$CODEX_BASE" ;;
  esac
}

remove_safe() {
  local target="$1"
  if [[ -L "$target" ]]; then
    rm -f "$target"
  elif [[ -e "$target" ]]; then
    rm -rf "$target"
  fi
}

install_dir() {
  local src="$1"
  local dst="$2"
  mkdir -p "$(dirname "$dst")"
  remove_safe "$dst"
  if [[ "$USE_LINK" -eq 1 ]]; then
    ln -s "$src" "$dst"
    echo "LINK"
  else
    cp -R "$src" "$dst"
    echo "COPY"
  fi
}

if [[ "$DOCTOR" -eq 1 ]]; then
  echo "=== BitRail v2 Doctor ==="
  for tool in git python3 python claude agy codex; do
    if command -v "$tool" >/dev/null 2>&1; then
      printf "  Tool %-8s: FOUND (%s)\n" "$tool" "$(command -v "$tool")"
    else
      printf "  Tool %-8s: NOT FOUND\n" "$tool"
    fi
  done
  echo ""
  for ag in claude agy codex; do
    sdir="$(skills_dir_for "$ag")"
    echo "[$ag] ($sdir)"
    for sk in "${SKILLS[@]}"; do
      p="$sdir/$sk"
      if [[ -f "$p/SKILL.md" ]]; then
        if [[ -L "$p" ]]; then mode="INSTALLED (LINK)"; else mode="INSTALLED (COPY)"; fi
        printf "  - %-12s: %s\n" "$sk" "$mode"
      else
        printf "  - %-12s: NOT INSTALLED\n" "$sk"
      fi
    done
    if [[ "$ag" == "claude" ]]; then
      if [[ -f "$HOME/.claude/agents/bitrail-critic.md" ]]; then
        printf "  - %-12s: INSTALLED\n" "critic-agent"
      else
        printf "  - %-12s: NOT INSTALLED\n" "critic-agent"
      fi
    fi
  done
  exit 0
fi

# Project / Team Repository Mode
if [[ -n "$PROJECT_DIR" ]]; then
  mkdir -p "$PROJECT_DIR"
  PROJ_ROOT="$(cd "$PROJECT_DIR" && pwd)"

  if [[ "$UNINSTALL" -eq 1 ]]; then
    echo "Uninstalling BitRail skills from project: $PROJ_ROOT"
    for sk in "${SKILLS[@]}"; do
      remove_safe "$PROJ_ROOT/.agents/skills/$sk"
      remove_safe "$PROJ_ROOT/.claude/skills/$sk"
    done
    remove_safe "$PROJ_ROOT/.claude/agents/bitrail-critic.md"
    echo "Done. Repository memory (.bitrail/ and AGENTS.md) was preserved."
    exit 0
  fi

  echo "Bootstrapping BitRail in project: $PROJ_ROOT"
  if [[ "$MEMORY_ONLY" -eq 0 ]]; then
    for sk in "${SKILLS[@]}"; do
      m1="$(install_dir "$SKILLS_SRC/$sk" "$PROJ_ROOT/.agents/skills/$sk")"
      install_dir "$SKILLS_SRC/$sk" "$PROJ_ROOT/.claude/skills/$sk" >/dev/null
      printf "  [skill] %-10s -> .agents/skills & .claude/skills (%s)\n" "$sk" "$m1"
    done
    mkdir -p "$PROJ_ROOT/.claude/agents"
    cp "$CLAUDE_CRITIC_SRC" "$PROJ_ROOT/.claude/agents/bitrail-critic.md"
    echo "  [agent] bitrail-critic -> .claude/agents/bitrail-critic.md"
  fi

  for rel in "AGENTS.md" "CLAUDE.md" ".bitrail/context.md" ".bitrail/rules.md" ".bitrail/decisions.md" ".bitrail/areas/.gitkeep"; do
    dst="$PROJ_ROOT/$rel"
    mkdir -p "$(dirname "$dst")"
    if [[ ! -e "$dst" || "$FORCE" -eq 1 ]]; then
      cp "$SKELETON_DIR/$rel" "$dst"
      echo "  [memory] created $rel"
    else
      echo "  [memory] kept existing $rel"
    fi
  done
  echo ""
  echo "Next step: open claude, agy, or codex in '$PROJ_ROOT' and run /br-init (or 'use br-init')."
  exit 0
fi

# Resolve Global Agents
SELECTED=()
if [[ -n "$AGENTS_CSV" ]]; then
  IFS=',' read -ra RAW_AG <<< "$AGENTS_CSV"
  for a in "${RAW_AG[@]}"; do
    clean="$(echo "$a" | tr '[:upper:]' '[:lower:]' | xargs)"
    [[ -n "$clean" ]] && SELECTED+=("$clean")
  done
else
  for ag in claude agy codex; do
    cdir="$(config_dir_for "$ag")"
    if command -v "$ag" >/dev/null 2>&1 || [[ -d "$cdir" ]]; then
      SELECTED+=("$ag")
    fi
  done
fi

if [[ "${#SELECTED[@]}" -eq 0 ]]; then
  echo "No supported CLIs (claude, agy, codex) detected. Pass --agents claude,agy,codex to force install." >&2
  exit 1
fi

if [[ "$UNINSTALL" -eq 1 ]]; then
  echo "Uninstalling global BitRail (br-*) skills..."
  for ag in "${SELECTED[@]}"; do
    sdir="$(skills_dir_for "$ag")"
    for sk in "${SKILLS[@]}"; do
      remove_safe "$sdir/$sk"
    done
    [[ "$ag" == "claude" ]] && remove_safe "$HOME/.claude/agents/bitrail-critic.md"
    echo "  [$ag] removed br-* skills from $sdir"
  done
  exit 0
fi

echo "Installing BitRail v2 globally for: ${SELECTED[*]}"
for ag in "${SELECTED[@]}"; do
  sdir="$(skills_dir_for "$ag")"
  for sk in "${SKILLS[@]}"; do
    mode="$(install_dir "$SKILLS_SRC/$sk" "$sdir/$sk")"
    printf "  [%-6s] %-10s -> %s (%s)\n" "$ag" "$sk" "$sdir/$sk" "$mode"
  done
  if [[ "$ag" == "claude" ]]; then
    mkdir -p "$HOME/.claude/agents"
    remove_safe "$HOME/.claude/agents/bitrail-critic.md"
    cp "$CLAUDE_CRITIC_SRC" "$HOME/.claude/agents/bitrail-critic.md"
    printf "  [%-6s] %-10s -> %s (COPY)\n" "$ag" "critic" "$HOME/.claude/agents/bitrail-critic.md"
  fi
done
echo ""
echo "BitRail v2 ready! Available skills: br-init, br-impact, br-spec, br-critic, br-ship"
