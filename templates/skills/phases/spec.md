# Fase: Spec

- **Papel:** Orquestrador (modo **somente leitura**). Compilar prompt original, `01-context.md`, `02-discovery.md` e `04-answers.json` na Spec Canônica pronta para execução *single-shot* pelo Executor.
- **Requisitos:** preencher `objective`, `non_goals`, `priorities` (ordem de desempate), `constraints`, `targets`, `contracts_and_behavior` (interfaces + edge cases), `execution_order`, `change_plan` cirúrgico arquivo a arquivo por `@projeto`, `risks` e `done_when`.
- **Regras de Escopo:** todo arquivo que o Executor precisará criar, modificar ou deletar DEVE constar em `change_plan` (o Diff Scope Guard bloqueia qualquer arquivo fora da lista no Gate 1). Nunca inclua arquivos `.koda/` em `change_plan` (atualizados na Fase 7).
- **Saída:** exclusivamente o bloco JSON delimitado por `<<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>` conforme Contrato C (`05-spec.json`):

```json
{
  "schema_version": 1,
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
  "risks": ["<risco>"],
  "done_when": ["<criterio objetivo>"]
}
```
