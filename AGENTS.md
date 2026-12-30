# BitRail v2.2 — Cockpit TUI, `br @project` Launcher & Agent-Native Kit

Kit minimalista Agent-Native com **Cockpit TUI ultra-leve (`br`)**, **auditoria zero-token de turnos humanos e tokens por etapa (`ledger.jsonl`)**, **roteamento automático Dual-Model (`Fast -> Strong`)** e memória arquitetural enxuta (`.bitrail/`) para **Claude Code (`claude`)**, **Antigravity (`agy`)** e **OpenAI Codex (`codex`)**.

## Verificação Focada
- Validar orçamentos de memória: `python skills/br-init/scripts/check_memory.py --strict`
- Validar mapa de impacto: `python skills/br-impact/scripts/impact.py skills/br-spec/SKILL.md`
- Testar lançador `br` (dry-run): `python cli/br.py --dry-run --agent claude "teste"`
- Relatório de auditoria: `python cli/br.py stats`
- Diagnóstico do auto-setup: `powershell -NoProfile -ExecutionPolicy Bypass -File .\setup.ps1 -Doctor`

## Fluxo Proporcional
- **Mudanças triviais (1-2 arquivos, ajustes de texto/regras):** Edite diretamente e valide com os comandos acima. Não abra Spec.
- **Mudanças estruturais (novas skills, TUI, telemetria ou instalador):** Use `br-spec` -> implementação -> `br-critic` -> `br-ship`.

## Skills locais
- Para sugestões de projetos e comandos do cockpit, consulte [.agents/skills/br-local-cockpit/SKILL.md](.agents/skills/br-local-cockpit/SKILL.md).

## Memória Arquitetural (`.bitrail/`)
- `.bitrail/context.md` — estrutura do kit, Cockpit TUI, telemetria JSONL e destinos por CLI
- `.bitrail/rules.md` — invariantes de zero wrapper tax, divulgação progressiva e deduplicação de tokens
- `.bitrail/decisions.md` — ADRs ativos da v2/v2.2 (e referência à v1 em `archive/v1-go-orchestrator`)
