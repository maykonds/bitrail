# Changelog — Intent Compiler Skill (`intent/intent-compiler.md`)

> **Política de governança:** esta skill é um componente versionado de produção. Agentes **não** podem reescrever `templates/skills/intent/intent-compiler.md` automaticamente; toda alteração exige evidência empírica, avaliação contra `evals/intent/rubric.md` + `evals/intent/fixtures.yaml` e aprovação humana explícita.

## v1.0.0 — 2026-11-30 (M20 — Etapa 1)
- Criação da skill universal `templates/skills/intent/intent-compiler.md` (independente da FSM, não injetada em `skills/global/`).
- Protocolo intelectual completo em 12 dimensões (*Intent Extraction* até *Silent Self-Review*), com regra de passthrough para demandas já estruturadas.
- Criação da rubrica (`rubric.md`, 10 critérios + 6 falhas críticas eliminatórias) e dos 8 casos de avaliação (`fixtures.yaml`, casos A–H).
- Comando experimental isolado `bitrail intent` (1 chamada read-only, sem iniciar `bitrail run`).
