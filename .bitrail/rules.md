# BitRail v2 — Regras e Invariantes

## Invariantes Invioláveis
1. **Zero Wrapper Tax:** O BitRail não envolve CLIs em subprocessos `-p`, não mantém FSM bloqueante e não depende de bibliotecas externas.
2. **Zero Dependências Externas:** Scripts auxiliares (`scripts/*.py`) usam exclusivamente Python 3 stdlib + `git`; instaladores usam PowerShell 5.1+ puro (`setup.ps1`) e Bash/POSIX puro (`setup.sh`).
3. **Divulgação Progressiva Estrita:** Todo `SKILL.md` deve ter `<= 90` linhas e frontmatter YAML (`name`, `description`). Templates longos ficam em `references/` para não inflar o contexto.
4. **Prefixo `br-` Exclusivo:** Toda skill distribuída começa com `br-` para evitar colisão com slash commands nativos (`/init`, `/plan`, `/review`) e garantir `--uninstall` seguro e cirúrgico.
5. **Segurança de Junctions/Symlinks:** Ao atualizar ou desinstalar no Windows, `setup.ps1` deve verificar `ReparsePoint` e remover junctions com `[System.IO.Directory]::Delete($path, $false)` para jamais apagar arquivos-fonte do repositório.
6. **Orçamentos de Memória (`check_memory.py`):**
   - `AGENTS.md` <= 60 linhas
   - `.bitrail/context.md` <= 160 linhas
   - `.bitrail/rules.md` <= 120 linhas
   - `.bitrail/decisions.md` <= 150 linhas
   - `.bitrail/areas/*.md` <= 100 linhas (com frontmatter `paths:` e `## Armadilhas`)

## Higiene de Toolchain (Nunca Commitar)
- `__pycache__/`, `*.pyc`, `.bitrail/specs/active/*`, `.DS_Store`, `Thumbs.db`.
- `setup.sh` deve manter quebras de linha LF (`\n`) para execução limpa em Linux/macOS/WSL/Git Bash.
