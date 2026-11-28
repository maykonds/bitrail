# Fase: Discovery

- **Papel:** Orquestrador (modo **somente leitura**). Mapear tecnicamente os `@projetos` envolvidos e levantar APENAS ambiguidades reais que alterem prioridades, contratos ou comportamento observável.
- **Restrições:** leia `01-context.md` primeiro; só abra specs passadas em `.koda/specs/` se `INDEX.md` indicar relação direta. Proibido perguntar algo legível no código ou em `.koda/`. Teto rígido de **5 perguntas**; se claro, retorne `status: "ready_for_spec"` com `questions: []`. Toda pergunta deve conter `why_it_matters` e `default` sensato; tipos `single_choice`/`multi_choice` exigem ao menos 2 `options`.
- **Saída:** resumo técnico enxuto em Markdown + 1 bloco JSON delimitado por `<<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>` conforme Contrato B (`03-questions.json`):

```json
{
  "schema_version": 1,
  "run_id": "<RUN_ID>",
  "status": "needs_clarification | ready_for_spec",
  "affected_projects": ["<project_id>"],
  "discovered_files": [{"project": "<id>", "path": "<relpath>", "role": "<papel>"}],
  "referenced_past_specs": [],
  "assumptions": [],
  "questions": [
    {
      "id": "Q1",
      "project": "<project_id>",
      "topic": "<topico>",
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
