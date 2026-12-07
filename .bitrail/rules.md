# BitRail — Regras e Invariantes

## Ordem de Prioridades (desempate estrito)
1. **Eficiência de tokens e determinismo:** pre-flight local em Go, chamadas `-p` *single-shot*, zero loops autônomos e entrega Git/PR com 0 tokens.
2. **Segurança e isolamento:** permissões `read-only` antes da execução, `git worktree` isolado por `@projeto`, Diff Scope Guard e aprovação humana explícita.
3. **Confiabilidade e auditabilidade:** FSM determinística em Go, handoff em disco (`~/.bitrail/runs/`), escrita atômica e contratos JSON validados.
4. **Ergonomia TUI:** interface responsiva estilo `lazygit`/`lazydocker`, 100% operável por teclado.

## Constraints Invioláveis
- **Zero loops autônomos abertos:** proibido `/goal` ou laços controlados por LLM. Limite rígido `max_fix_passes: 1` (falha persistente -> `ESCALATED`).
- **Desacoplamento Motor ↔ TUI:** `internal/orchestrator` NUNCA importa `bubbletea` ou `lipgloss`; comunicação exclusivamente por canais tipados (`<-chan Event`) e métodos de comando.
- **Zero processos órfãos:** subprocessos de CLI local rodam em process group isolado (`Setpgid: true` em Unix / Job Object em Windows) e são encerrados em cancelamento ou timeout.
- **Permissões por fase:** `Discovery`, `Spec`, `Critic` e `Init-Repo` sempre `read-only`. Escrita só em `Execute` (código no worktree) e `Consolidate` (`.bitrail/` no worktree).
- **Persistência atômica:** toda gravação em `~/.bitrail/` usa arquivo temporário no mesmo diretório + `os.Rename`.
- **Entrega Git/PR 100% determinística:** `internal/gitops` executa branch, commits, push, corpo do PR (`text/template`) e abertura de PR (`gh`/`tea`, resolução local por `origin` + `exec.LookPath` fail-fast antes do 1º commit) com 0 tokens.
- **Anti-bloat de memória (Budget Guard):** `AGENTS.md <= 80`, `.bitrail/context.md <= 200`, `.bitrail/rules.md <= 150`, `.bitrail/decisions.md <= 200` linhas; `max_compaction_passes: 1`.

## Regras de Contratos JSON e Prompts
- Delimitadores obrigatórios: `<<<BITRAIL_JSON_START>>>` ... `<<<BITRAIL_JSON_END>>>` (fallback: último bloco JSON cercado válido).
- Todo prompt de fase que exige JSON deve incluir inline o schema exato do Contrato e os valores explícitos de `run_id`/`pass` para evitar retries de reparo.
- `03-questions.json`: `len(questions) <= 5` por rodada (`guardrails.max_discovery_rounds <= 2`, 2ª rodada só com respostas + `unknowns`); premissa `confidence: "low"` sem pergunta correspondente força `status = "needs_clarification"`; premissas rejeitadas em lote (`Space` na TUI) seguem para a Spec como premissas falsas sem contar no teto de perguntas.
- Política legado (`maturity: legacy`): resolvida em Go em `ResolveEffectivePolicy` (não rebaixável por `--profile fast`, prompt ou `IntentIR`), exige `characterization[]` para arquivos modificados sem teste em `01-impact.json` (validado em `base_sha` e no resultado no Gate 1), devolve Spec uma vez com feedback `"dividir em etapas"` acima de `legacy.max_plan_files` (8) ou `legacy.max_areas` (2) salvo aprovação humana explícita, e reprova como `major` chamadores impactados ignorados no Critic.
- `done_when` verificável: objetos `{criterion, verify}` rodam no Gate 1; strings manuais viram checklist do Blind Critic.
- `07-review.json`: Go força `verdict = "reject"` se existir qualquer defeito com `severity` em `{"blocker", "major"}`.
- Extensão de escopo: só defeitos `blocker`/`major` com `scope_extension` liberam arquivos fora do `CHANGE PLAN` (caminho relativo seguro, nunca `.bitrail/`/`AGENTS.md`, máx. 8 por run). A liberação é determinística em Go, cumulativa em `07-scope-extensions.json`, registrada em `06-gate1.json.scope_extensions` e válida no FIX_PASS, no Scope Guard, no resume e no PR.
- Reparo de JSON malformado: reparo determinístico em Go primeiro; depois máx. `max_json_repair_retries: 2`, enviando apenas o trecho a partir do último `START` (ou a cauda) + erro do parser Go + schema da skill de fase.

## Regras de Processo e Testes
- Implementar estritamente 1 milestone por sessão (`M1 -> M2 -> M3 -> M4 -> M5`).
- Validação obrigatória ao final de cada milestone: `go vet ./...`, `go test -race ./...` e `go build ./cmd/bitrail`.
- Testes assíncronos da FSM devem compartilhar `runID` de forma thread-safe e usar `core.autocrlf=false` em repositórios Git temporários.
