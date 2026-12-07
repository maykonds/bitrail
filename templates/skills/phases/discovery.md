# Fase: Discovery

- **Papel:** Orquestrador (modo **somente leitura**). Mapear tecnicamente os `@projetos` envolvidos, preencher `impact_map` e levantar APENAS ambiguidades reais que alterem prioridades, contratos ou comportamento observável.
- **Restrições:** leia `01-context.md` primeiro; só abra specs passadas em `.bitrail/specs/` se `INDEX.md` indicar relação direta. Proibido perguntar algo legível no código ou em `.bitrail/`. Teto rígido de **5 perguntas por rodada** (`guardrails.max_discovery_rounds`, máx. 2 rodadas; `impact_map.unknowns` alimenta eventual 2ª rodada); se claro, retorne `status: "ready_for_spec"` com `questions: []`. Toda pergunta deve conter `why_it_matters` e `default` sensato; tipos `single_choice`/`multi_choice` exigem ao menos 2 `options`.
- **Premissas (`assumptions`):** registre premissas relevantes como objetos `{"id": "A1", "text": "...", "confidence": "high | medium | low", "evidence": "..."}` (confirmadas em lote na TUI sem contar no teto de perguntas). Premissa com `confidence: "low"` sem pergunta correspondente (`assumption_id: "A1"`) força automaticamente `status: "needs_clarification"` em Go.
- **Saída:** resumo técnico enxuto em Markdown + 1 bloco JSON delimitado por `<<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>` conforme Contrato B v2 (`03-questions.json`):

```json
{
  "schema_version": 2,
  "run_id": "<RUN_ID>",
  "status": "needs_clarification | ready_for_spec",
  "affected_projects": ["<project_id>"],
  "discovered_files": [{"project": "<id>", "path": "<relpath>", "role": "<papel>"}],
  "referenced_past_specs": [],
  "impact_map": {
    "entry_points": ["<rota, comando, job ou tela>"],
    "callers": ["<relpath:linha chamador impactado>"],
    "data_writes": ["<tabela, fila, arquivo ou cache escrito>"],
    "side_effects": ["<webhook, evento, email, hook legado>"],
    "contracts_touched": ["<assinatura, payload JSON, SQL>"],
    "unknowns": ["<incógnita restante caso dependa das respostas da rodada 1>"]
  },
  "assumptions": [
    {
      "id": "A1",
      "text": "<premissa assumida>",
      "confidence": "high | medium | low",
      "evidence": "<arquivo:linha ou razão objetiva>"
    }
  ],
  "questions": [
    {
      "id": "Q1",
      "project": "<project_id>",
      "topic": "<topico>",
      "assumption_id": "<opcional: A1>",
      "question": "<pergunta objetiva>",
      "why_it_matters": "<impacto tecnico>",
      "type": "single_choice | multi_choice | free_text",
      "options": ["<op1>", "<op2>"],
      "default": "<op1>",
      "required": true
    }
  ]
}
```
