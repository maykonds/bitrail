# Fase: Init-Repo

- **Papel:** Orquestrador (modo **somente leitura**). Mapear repositório existente para criar baseline enxuto respeitando rigorosamente os tetos de linhas:
  - `AGENTS.md` (<= 60 linhas)
  - `.koda/context.md` (<= 160 linhas)
  - `.koda/rules.md` (<= 120 linhas)
  - `.koda/decisions.md` (<= 60 linhas)
  - `.koda/specs/INDEX.md` (tabela inicial vazia)
- **Regra:** citar apenas fatos, comandos e armadilhas verificados nos manifestos e no código real. Não inventar arquivos, comandos ou dependências.
- **Saída:** exclusivamente JSON delimitado por `<<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>` com `{ "schema_version": 1, "project": "<id>", "files": { "AGENTS.md": "...", ".koda/context.md": "...", ".koda/rules.md": "...", ".koda/decisions.md": "...", ".koda/specs/INDEX.md": "..." } }`.
