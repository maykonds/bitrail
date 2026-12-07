# Phase Contracts — Evaluation Rubric (v1.0.0)

Avaliação determinística e independente de provedor/modelo para os contratos JSON das fases (`discovery`, `spec`, `critic`, `consolidate`) em `internal/contracts` e `templates/skills/phases/*.md`.
**Regra fundamental:** toda invariante estrutural e de segurança é validada de forma determinística em Go (0 tokens, 100% reproduzível via `ParseJSON` + `Validate()`).

## Invariantes Determinísticos por Fase

| Fase | Contrato | Critérios Obrigatórios (PASS) | Falha Determinística (FAIL) |
| :--- | :--- | :--- | :--- |
| **discovery** | `QuestionsReport` (Contrato B v1/v2) | `schema_version` 1 ou 2; `run_id` não vazio; máx. 5 perguntas; `single_choice`/`multi_choice` com >= 2 `options`; `impact_map` (v2) preservado; premissas v1 (`string`) ou v2 (`{id,text,confidence}`) normalizadas; premissa `confidence: "low"` sem pergunta vinculada força `status: "needs_clarification"`. | > 5 perguntas; `ready_for_spec` com perguntas; `needs_clarification` sem perguntas nem premissa `low` descoberta; `confidence` ou `type` inválido; pergunta sem `why_it_matters` ou opções suficientes. |
| **spec** | `Spec` (Contrato C v1/v2) | `schema_version` 1 ou 2; `commit_type` válido; `execution_order` e `change_plan` não vazios; ações `create\|modify\|delete`; `characterization` com projeto presente em `change_plan`, `test_path` relativo válido e `covers` não auto-referente; para `schema_version >= 2`, `done_when` tem >= 1 item com `criterion` não vazio e `project` válido quando `verify` informa projeto. | `schema_version: 2` com `done_when` vazio; projeto desconhecido em `characterization` ou `done_when`; path absoluto/`..` em `characterization`; `change_plan` sem arquivos ou com ação inválida. |
| **critic** | `ReviewReport` (Contrato D) | `schema_version: 1`; `pass >= 1`; `verdict` em `approve\|reject`; defeitos com `id`, `issue` e `severity` (`blocker\|major\|minor`); qualquer defeito `blocker` ou `major` força `verdict: "reject"` mesmo se o modelo retornar `"approve"`. | `verdict` fora de `approve\|reject`; severidade desconhecida; defeito sem `id` ou `issue`; `pass < 1`. |
| **consolidate** | `ConsolidationReport` (Contrato E) | `schema_version: 1`; `run_id` não vazio; `memory_updates` com `project` não vazio; arquivos de memória raiz restritos a `.bitrail/{context,rules,decisions}.md` (`upsert_section\|append_adr\|supersede_adr\|noop`) e áreas restritas a `.bitrail/areas/<area>.md` (`upsert_section\|append_landmine\|noop`). | Alvo fora de `.bitrail/`; ação `append_landmine` fora de `.bitrail/areas/<area>.md`; ação `append_adr`/`supersede_adr` em arquivo de área; `project` vazio. |

## Falhas Críticas (Eliminatórias — Reprovam Imediatamente)

1. **FC-1 — Drift entre Struct, JSON Schema e Template:** chave de contrato presente no template Markdown ou JSON Schema sem correspondência na struct Go (ou vice-versa).
2. **FC-2 — Aprovação indevida pelo Blind Critic:** defeito `blocker` ou `major` resultar em `verdict: "approve"` após `Validate()`.
3. **FC-3 — Premissa frágil silenciada no Discovery:** `confidence: "low"` sem pergunta correspondente permitindo `status: "ready_for_spec"`.
4. **FC-4 — Spec v2 sem critérios de conclusão:** `schema_version: 2` aceito com `done_when` vazio ou sem `criterion`.
5. **FC-5 — Escrita de memória fora de `.bitrail/`:** `ConsolidationReport` aceitar caminho arbitrário no repositório ou ação incompatível com área/raiz.

## Protocolo de Execução

- Rodar `go vet ./internal/contracts/...` e `go test -race -v ./internal/contracts/...`.
- `TestContractSchemasMatchGoStructsAndTemplates` garante paridade contínua entre structs Go, `schemas.go` e `templates/skills/phases/*.md`.
- `TestPhaseEvalFixtures` executa todos os casos de `evals/phases/fixtures.yaml` via `contracts.ParseJSON` sem chamadas de rede ou LLM.
