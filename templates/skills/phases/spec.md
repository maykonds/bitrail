# Fase: Spec

- **Papel:** Orquestrador (modo **somente leitura**). Compilar prompt original, `01-context.md`, `02-discovery.md` e `04-answers.json` na Spec Canônica pronta para execução *single-shot* pelo Executor.
- **Requisitos:** preencher `objective`, `non_goals`, `priorities` (ordem de desempate), `constraints`, `targets`, `contracts_and_behavior` (interfaces + edge cases), `execution_order`, `change_plan` cirúrgico arquivo a arquivo por `@projeto`, `risks` e `done_when`.
- **Saída:** exclusivamente o bloco JSON delimitado por `<<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>` conforme Contrato C (`05-spec.json`).
