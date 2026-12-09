# BitRail v2.1 — Regras e Invariantes

## Invariantes Invioláveis
1. **Zero Wrapper Tax (Passthrough Puro):** `cli/br.py` resolve `@projeto` + flags de modelo e entrega o TTY diretamente ao processo interativo nativo (`claude`, `agy`, `codex`). Nunca prender o agente em `-p` headless nem impor Gates bloqueantes fora da sessão.
2. **Zero Dependências Externas:** Todos os scripts Python (`cli/br.py`, `impact.py`, `check_memory.py`) usam exclusivamente Python 3 stdlib; instaladores usam PowerShell 5.1+ puro e Bash/POSIX puro.
3. **Divulgação Progressiva Estrita:** Todo `SKILL.md` deve ter `<= 90` linhas e frontmatter YAML (`name`, `description`). Templates longos ficam em `references/`.
4. **Prefixo `br-` e Hook Demarcado:** Skills usam prefixo `br-`, subagentes Claude usam `bitrail-*.md`, e hooks de shell usam `# >>> bitrail >>> ... # <<< bitrail <<<` para que `--uninstall` remova 100% sem resíduos.
5. **Segurança de Junctions/Symlinks:** No Windows, `setup.ps1` sempre checa `ReparsePoint` e remove junctions via `[System.IO.Directory]::Delete($path, $false)` para jamais deletar arquivos-fonte.
6. **Sincronia de Modelo Forte nos Subagentes Claude:** Alterar `claude.strong_model` via `br models set` deve sincronizar `model:` no frontmatter de `~/.claude/agents/bitrail-{architect,critic}.md`.
7. **Orçamentos de Memória (`check_memory.py`):**
   - `AGENTS.md` <= 60 linhas | `.bitrail/context.md` <= 160 | `.bitrail/rules.md` <= 120 | `.bitrail/decisions.md` <= 150 | `.bitrail/areas/*.md` <= 100.

## Higiene de Toolchain (Nunca Commitar)
- `__pycache__/`, `*.pyc`, `.bitrail/specs/active/*`, `.DS_Store`, `Thumbs.db`.
- `.gitattributes` garante LF (`\n`) em `*.sh` e `*.py`.
