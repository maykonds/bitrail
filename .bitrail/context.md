# BitRail v2.2 — Contexto Arquitetural

## Estrutura do Repositório
- `setup.ps1` / `setup.sh` — Auto-setup multiplataforma (skills `br-*`, subagentes, shim `~/.local/bin/br` e autocomplete `@projeto`).
- `cli/br.py` — Lançador *passthrough* (`br`, `br @proj`, `br plan @proj`, `br stats`, `br resume`, `br scan`, `br use`, `br models`). Estado em `~/.config/bitrail/config.json`.
- `cli/tui.py` — **Spotlight Cockpit TUI** (0 dependências externas, ANSI Tokyo Night, 1 coluna contextual): abre direto no prompt `❯` com syntax highlight (`@projeto` / `/br-*`), lista única adaptativa (Demandas Recentes com detalhamento inline por etapa, `@projetos` ou `/skills`), atalhos `^A`/`^P`/`^X`/`^R` + modo lista (`↓` -> `a`/`m`/`x`/`r`/`q`), padrão `Stay: ON` e suspensão limpa de TTY.
- `cli/telemetry.py` — **Motor de Auditoria Zero-Token** (`~/.config/bitrail/ledger.jsonl`): lê os JSONLs nativos gravados em disco por `claude`, `agy` e `codex` (incluindo subagentes) para contabilizar instruções humanas (`user_turns`), tokens deduplicados por etapa/modelo (`Main` vs `Spec Architect` / `Blind Critic`) e custo equivalente em USD.
- `cli/shims/` — `bitrail-profile.ps1` (AST parser anti-splatting no PowerShell + `Register-ArgumentCompleter`) e `bitrail-completion.sh` (Bash/Zsh).
- `agents/claude/bitrail-{architect,critic}.md` — Subagentes read-only fixados em `model: opus`.
- `skills/br-{init,impact,spec,critic,ship}/` — Skills universais com `impact.py` e `check_memory.py` (0 tokens).
- `templates/repo-skeleton/` — Esqueleto base copiado por `setup --project`.

## Destinos de Descoberta, Roteamento Dual-Model e Fontes de Auditoria
| CLI | Sessão Principal (`br @proj`) | Subagentes (`br-spec` / `br-critic`) | Fonte Local de Telemetria JSONL (0 tokens) |
| --- | --- | --- | --- |
| **Claude (`claude`)** | `sonnet` (`medium`) | `bitrail-{architect,critic}` (`opus`) | `~/.claude/projects/*/<uuid>.jsonl` + `<uuid>/subagents/*.jsonl` |
| **Antigravity (`agy`)** | `gemini-4-carbon-medium` | `research` (`Model: "pro"`) | `~/.gemini/antigravity-cli/brain/<id>/.system_generated/logs/transcript.jsonl` |
| **Codex (`codex`)** | `gpt-6.2-sol` (`medium`) | Read-only review/planning subagent | `${CODEX_HOME:-~/.codex}/sessions/YYYY/MM/DD/rollout-*-<uuid>.jsonl` |
