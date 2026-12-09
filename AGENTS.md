# BitRail v2 — Agent-Native Spec & Legacy Kit

Kit minimalista 100% Agent-Native de skills (`br-*`), subagente Blind Critic read-only, memória arquitetural viva com orçamento de linhas (`.bitrail/`) e mapa de impacto Git determinístico para **Claude Code (`claude`)**, **Antigravity (`agy`)** e **OpenAI Codex (`codex`)**.

## Verificação Focada
- Validar orçamentos de memória: `python skills/br-init/scripts/check_memory.py --strict`
- Validar mapa de impacto: `python skills/br-impact/scripts/impact.py skills/br-spec/SKILL.md`
- Diagnóstico do auto-setup (Windows): `powershell -ExecutionPolicy Bypass -File .\setup.ps1 -Doctor`
- Validar sintaxe do auto-setup (Unix): `bash -n setup.sh`

## Fluxo Proporcional
- **Mudanças triviais (1-2 arquivos, ajustes de texto/regras):** Edite diretamente e valide com os comandos acima. Não abra Spec.
- **Mudanças estruturais (novas skills, mudanças de contrato/instalador):** Use `br-spec` -> implementação -> `br-critic` -> `br-ship`.

## Memória Arquitetural (`.bitrail/`)
- `.bitrail/context.md` — estrutura do kit, destinos de instalação por CLI e scripts 0-token
- `.bitrail/rules.md` — invariantes das skills, divulgação progressiva e segurança de links/junctions
- `.bitrail/decisions.md` — ADRs ativos da v2 (e referência ao arquivo da v1 em `archive/v1-go-orchestrator`)
