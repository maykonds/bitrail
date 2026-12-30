#!/usr/bin/env bash
# BitRail v3 Auto-Setup: Go Control Plane binary (`bitrail` / `br`), Skills (br-*), and Dual-Model Subagents.
set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SKILLS_SRC="$KIT_ROOT/skills"
CLAUDE_AGENTS_SRC="$KIT_ROOT/agents/claude"
SKELETON_DIR="$KIT_ROOT/templates/repo-skeleton"
COMPLETION_SRC="$KIT_ROOT/cli/shims/bitrail-completion.sh"

SKILLS=("br-init" "br-impact" "br-spec" "br-critic" "br-ship" "br-specialize")
CLAUDE_SUBAGENTS=("bitrail-architect.md" "bitrail-critic.md")

LOCAL_BIN="$HOME/.local/bin"
BITRAIL_CFG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/bitrail"
COMPLETION_DST="$BITRAIL_CFG_DIR/completion.sh"

USE_LINK=0
PROJECT_DIR=""
MEMORY_ONLY=0
AGENTS_CSV=""
NO_PROFILE_HOOK=0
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
  --no-profile-hook    Do not append PATH/completion block to ~/.bashrc or ~/.zshrc
  --force              With --project, overwrite existing memory skeleton files
  --uninstall          Cleanly remove br-* skills, subagents, br shim, and shell completion hook
  --doctor             Diagnose detected CLIs, br launcher, and installed br-* skills
  -h, --help           Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --link) USE_LINK=1; shift ;;
    --project) PROJECT_DIR="$2"; shift 2 ;;
    --memory-only) MEMORY_ONLY=1; shift ;;
    --agents) AGENTS_CSV="$2"; shift 2 ;;
    --no-profile-hook) NO_PROFILE_HOOK=1; shift ;;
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

install_br_launcher() {
  if ! command -v go >/dev/null 2>&1; then
    echo "Error: Go toolchain ('go') is required to build BitRail v3 (cmd/bitrail)." >&2
    exit 1
  fi
  mkdir -p "$LOCAL_BIN" "$BITRAIL_CFG_DIR"
  (cd "$KIT_ROOT" && go build -o "$LOCAL_BIN/bitrail.new" ./cmd/bitrail)
  mv -f "$LOCAL_BIN/bitrail.new" "$LOCAL_BIN/bitrail"
  chmod +x "$LOCAL_BIN/bitrail"
  remove_safe "$LOCAL_BIN/br"
  ln -s "$LOCAL_BIN/bitrail" "$LOCAL_BIN/br"
  cp "$COMPLETION_SRC" "$COMPLETION_DST"
  printf "  [cli   ] %-10s -> %s\n" "bitrail" "$LOCAL_BIN/bitrail"
  printf "  [cli   ] %-10s -> %s\n" "br" "$LOCAL_BIN/br"

  if [[ "$NO_PROFILE_HOOK" -eq 0 ]]; then
    local hook_block
    hook_block=$(cat <<EOF
# >>> bitrail >>>
export PATH="\$HOME/.local/bin:\$PATH"
[ -f "$COMPLETION_DST" ] && . "$COMPLETION_DST"
# <<< bitrail <<<
EOF
)
    for rc in "$HOME/.bashrc" "$HOME/.zshrc"; do
      if [[ -f "$rc" ]]; then
        if grep -q "# >>> bitrail >>>" "$rc"; then
          python3 -c '
import re, sys
from pathlib import Path
p = Path(sys.argv[1])
block = sys.argv[2]
txt = p.read_text(encoding="utf-8")
txt = re.sub(r"(?s)# >>> bitrail >>>.*?# <<< bitrail <<<", block, txt)
p.write_text(txt, encoding="utf-8")
' "$rc" "$hook_block" 2>/dev/null || true
        else
          printf "\n%s\n" "$hook_block" >> "$rc"
        fi
        printf "  [shell ] hooked PATH + @project Tab-complete in %s\n" "$rc"
      fi
    done
  fi
}

uninstall_br_launcher() {
  remove_safe "$LOCAL_BIN/bitrail"
  remove_safe "$LOCAL_BIN/br"
  remove_safe "$COMPLETION_DST"
  for rc in "$HOME/.bashrc" "$HOME/.zshrc"; do
    if [[ -f "$rc" ]] && grep -q "# >>> bitrail >>>" "$rc"; then
      python3 -c '
import re, sys
from pathlib import Path
p = Path(sys.argv[1])
txt = p.read_text(encoding="utf-8")
txt = re.sub(r"(?s)\n?# >>> bitrail >>>.*?# <<< bitrail <<<\n?", "\n", txt)
p.write_text(txt, encoding="utf-8")
' "$rc" 2>/dev/null || true
      printf "  [shell ] removed BitRail hook from %s\n" "$rc"
    fi
  done
}

if [[ "$DOCTOR" -eq 1 ]]; then
  echo "=== BitRail v3 Doctor ==="
  for tool in git go python3 python bitrail br claude agy codex; do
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
        printf "  - %-16s: %s\n" "$sk" "$mode"
      else
        printf "  - %-16s: NOT INSTALLED\n" "$sk"
      fi
    done
    if [[ "$ag" == "claude" ]]; then
      for sub in "${CLAUDE_SUBAGENTS[@]}"; do
        if [[ -f "$HOME/.claude/agents/$sub" ]]; then
          printf "  - %-16s: INSTALLED\n" "${sub%.md}"
        else
          printf "  - %-16s: NOT INSTALLED\n" "${sub%.md}"
        fi
      done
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
    for sub in "${CLAUDE_SUBAGENTS[@]}"; do
      remove_safe "$PROJ_ROOT/.claude/agents/$sub"
    done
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
    for sub in "${CLAUDE_SUBAGENTS[@]}"; do
      cp "$CLAUDE_AGENTS_SRC/$sub" "$PROJ_ROOT/.claude/agents/$sub"
      echo "  [agent] $sub -> .claude/agents/$sub"
    done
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
  echo "Next step: run 'br add $(basename "$PROJ_ROOT") \"$PROJ_ROOT\"' or open your CLI and run /br-init."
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
  echo "Uninstalling global BitRail (br-* skills, subagents, and br CLI)..."
  for ag in "${SELECTED[@]}"; do
    sdir="$(skills_dir_for "$ag")"
    for sk in "${SKILLS[@]}"; do
      remove_safe "$sdir/$sk"
    done
    if [[ "$ag" == "claude" ]]; then
      for sub in "${CLAUDE_SUBAGENTS[@]}"; do
        remove_safe "$HOME/.claude/agents/$sub"
      done
    fi
    echo "  [$ag] removed br-* skills from $sdir"
  done
  uninstall_br_launcher
  echo "  [cli ] removed br launcher shim (config preserved in ~/.config/bitrail/config.json)"
  exit 0
fi

echo "Installing BitRail v3 globally for: ${SELECTED[*]}"
for ag in "${SELECTED[@]}"; do
  sdir="$(skills_dir_for "$ag")"
  for sk in "${SKILLS[@]}"; do
    mode="$(install_dir "$SKILLS_SRC/$sk" "$sdir/$sk")"
    printf "  [%-6s] %-10s -> %s (%s)\n" "$ag" "$sk" "$sdir/$sk" "$mode"
  done
  if [[ "$ag" == "claude" ]]; then
    mkdir -p "$HOME/.claude/agents"
    for sub in "${CLAUDE_SUBAGENTS[@]}"; do
      remove_safe "$HOME/.claude/agents/$sub"
      cp "$CLAUDE_AGENTS_SRC/$sub" "$HOME/.claude/agents/$sub"
      short="${sub#bitrail-}"
      printf "  [%-6s] %-10s -> %s (COPY)\n" "$ag" "${short%.md}" "$HOME/.claude/agents/$sub"
    done
  fi
done
install_br_launcher
echo ""
echo "BitRail v3 ready! Run 'br' (Cockpit TUI), 'br ui' (Web UI), or 'br --help'."
