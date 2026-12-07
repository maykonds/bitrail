# Fase: Init-Repo

- **Papel:** Orquestrador (modo **somente leitura**). Mapear repositório existente para criar baseline enxuto respeitando rigorosamente os tetos de linhas:
  - `AGENTS.md` (<= 60 linhas)
  - `.bitrail/context.md` (<= 160 linhas)
  - `.bitrail/rules.md` (<= 120 linhas)
  - `.bitrail/decisions.md` (<= 60 linhas)
  - `.bitrail/specs/INDEX.md` (tabela inicial vazia)
- **Regra:** citar apenas fatos, comandos e armadilhas verificados nos manifestos e no código real. Não inventar arquivos, comandos ou dependências.
- **Saída:** exclusivamente JSON delimitado por `<<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>` com `{ "schema_version": 1, "project": "<id>", "files": { "AGENTS.md": "...", ".bitrail/context.md": "...", ".bitrail/rules.md": "...", ".bitrail/decisions.md": "...", ".bitrail/specs/INDEX.md": "..." } }`.
