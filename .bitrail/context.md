# BitRail v2 — Contexto Arquitetural

## Estrutura do Repositório
- `setup.ps1` / `setup.sh` — Auto-setup multiplataforma (global, `--link`, `--project`, `--memory-only`, `--doctor`, `--uninstall`).
- `agents/claude/bitrail-critic.md` — Subagente nativo read-only (`tools: Read, Grep, Glob, Bash`) instalado em `~/.claude/agents/`.
- `skills/br-init/` — Bootstrap de memória enxuta (`AGENTS.md`, `CLAUDE.md`, `.bitrail/*`), mapeamento de áreas (`.bitrail/areas/*.md`) e `scripts/check_memory.py`.
- `skills/br-impact/` — Mapa de impacto determinístico em legado (`scripts/impact.py`: co-change, hotspots 90d, chamadores `git grep`, cobertura de testes e ativação de áreas).
- `skills/br-spec/` — Fluxo Spec-Driven proporcional sob demanda (`.bitrail/specs/active/<slug>.md`).
- `skills/br-critic/` — Delegação de revisão cega (Blind Critic) para subagente isolado read-only nos 3 CLIs.
- `skills/br-ship/` — Higiene automática de ruídos de toolchain (ex.: `android/local.properties`) + geração de PR padronizada para QA.
- `templates/repo-skeleton/` — Esqueleto base copiado por `setup --project`.

## Destinos de Descoberta Nativa por CLI
| CLI | Global (Usuário) | Repositório (Equipe / Git) | Subagente Blind Critic |
| --- | --- | --- | --- |
| **Claude Code (`claude`)** | `~/.claude/skills/br-*/` | `.claude/skills/br-*/` | `~/.claude/agents/bitrail-critic.md` (ou `.claude/agents/`) |
| **Antigravity (`agy`)** | `~/.gemini/config/skills/br-*/` | `.agents/skills/br-*/` | Built-in `research` read-only subagent |
| **OpenAI Codex (`codex`)** | `${CODEX_HOME:-~/.codex}/skills/br-*/` | `.agents/skills/br-*/` | Read-only review subagent delegation |
