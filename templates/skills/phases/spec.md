# Fase: Spec

- **Papel:** Orquestrador (modo **somente leitura**). Compilar prompt original, `01-context.md`, `02-discovery.md` e `04-answers.json` (respeitando rigorosamente quaisquer `# PREMISSAS FALSAS` rejeitadas pelo humano) na Spec Canônica pronta para execução *single-shot* pelo Executor.
- **Requisitos:** preencher `objective`, `non_goals`, `priorities` (ordem de desempate), `constraints`, `targets`, `contracts_and_behavior` (interfaces + edge cases), `execution_order`, `change_plan` cirúrgico arquivo a arquivo por `@projeto`, `characterization` (quando aplicável), `risks` e `done_when`.
- **Política Legado (`maturity: legacy`):** respeite os limites de fatia (`legacy.max_plan_files`, padrão 8; `legacy.max_areas`, padrão 2) — se exceder, divida em etapas mantendo apenas a 1ª etapa em `change_plan` e registrando as seguintes em `non_goals`. Quando um arquivo modificado (`action: "modify"`) não tiver teste em `01-impact.json`, `characterization[]` é **obrigatório** (`test_path` cobre `covers[]` e deve passar em `base_sha` e no resultado, exceto itens declarados em `expected_behavior_change`).
- **`done_when` verificável:** prefira objetos `{"criterion": "...", "verify": "<comando executado pelo Gate 1>", "project": "<id>"}`; strings puras (ou `verify: ""`) viram critérios manuais auditados pelo Blind Critic.
- **Regras de Escopo:** todo arquivo que o Executor precisará criar, modificar ou deletar DEVE constar em `change_plan` (o Diff Scope Guard bloqueia qualquer arquivo fora da lista no Gate 1). Nunca inclua arquivos `.bitrail/` em `change_plan` (atualizados na Fase 7).
- **Saída:** exclusivamente o bloco JSON delimitado por `<<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>` conforme Contrato C (`05-spec.json`):

```json
{
  "schema_version": 2,
  "run_id": "<RUN_ID>",
  "title": "<titulo curto>",
  "commit_type": "feat | fix | refactor | chore | perf",
  "branch_slug": "<slug-kebab-case>",
  "objective": "<objetivo verificavel>",
  "non_goals": ["<fora de escopo>"],
  "priorities": ["<prioridade 1>"],
  "constraints": ["<invariante inviolavel>"],
  "targets": [{"project": "<id>", "runtime": "<runtime>", "budgets": "<orcamentos>"}],
  "contracts_and_behavior": {"interfaces": ["<contrato>"], "edge_cases": ["<borda>"]},
  "execution_order": ["<project_id>"],
  "change_plan": [
    {
      "project": "<project_id>",
      "files": [{"path": "<relpath>", "action": "create | modify | delete", "intent": "<objetivo cirurgico>"}],
      "verification_commands": ["<comando de teste/lint>"]
    }
  ],
  "characterization": [
    {
      "project": "<project_id>",
      "test_path": "<relpath do teste de caracterizacao>",
      "covers": ["<relpath sem teste modificado>"],
      "expected_behavior_change": ["<opcional: nome do teste/caso cujo comportamento muda>"]
    }
  ],
  "qa_scenarios": [
    {"flow": "<fluxo de verificacao>", "expected": "<comportamento esperado>", "type": "automated"}
  ],
  "risks": ["<risco>"],
  "done_when": [
    {"criterion": "<criterio verificavel>", "verify": "<comando Gate 1>", "project": "<project_id>"},
    "<criterio manual verificado pelo Blind Critic>"
  ]
}
```
