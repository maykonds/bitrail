# KODA — Regras e Invariantes

## Ordem de Prioridades (desempate estrito)
1. **Eficiência de tokens e determinismo:** pre-flight local em Go, chamadas `-p` *single-shot*, zero loops autônomos e entrega Git/PR com 0 tokens.
2. **Segurança e isolamento:** permissões `read-only` antes da execução, `git worktree` isolado por `@projeto`, Diff Scope Guard e aprovação humana explícita.
3. **Confiabilidade e auditabilidade:** FSM determinística em Go, handoff em disco (`~/.koda/runs/`), escrita atômica e contratos JSON validados.
4. **Ergonomia TUI:** interface responsiva estilo `lazygit`/`lazydocker`, 100% operável por teclado.

## Constraints Invioláveis
- **Zero loops autônomos abertos:** proibido `/goal` ou laços controlados por LLM. Limite rígido `max_fix_passes: 1` (falha persistente -> `ESCALATED`).
- **Desacoplamento Motor ↔ TUI:** `internal/orchestrator` NUNCA importa `bubbletea` ou `lipgloss`; comunicação exclusivamente por canais tipados (`<-chan Event`) e métodos de comando.
- **Zero processos órfãos:** subprocessos de CLI local rodam em process group isolado (`Setpgid: true` em Unix / Job Object em Windows) e são encerrados em cancelamento ou timeout.
- **Permissões por fase:** `Discovery`, `Spec`, `Critic` e `Init-Repo` sempre `read-only`. Escrita só em `Execute` (código no worktree) e `Consolidate` (`.koda/` no worktree).
- **Persistência atômica:** toda gravação em `~/.koda/` usa arquivo temporário no mesmo diretório + `os.Rename`.
- **Entrega Git/PR 100% determinística:** `internal/gitops` executa branch, commits, push, corpo do PR (`text/template`) e abertura de PR (`gh`/`tea`, resolução local por `origin` + `exec.LookPath` fail-fast antes do 1º commit) com 0 tokens.
- **Anti-bloat de memória (Budget Guard):** `AGENTS.md <= 80`, `.koda/context.md <= 200`, `.koda/rules.md <= 150`, `.koda/decisions.md <= 200` linhas; `max_compaction_passes: 1`.

## Regras de Contratos JSON e Prompts
- Delimitadores obrigatórios: `<<<KODA_JSON_START>>>` ... `<<<KODA_JSON_END>>>` (fallback: último bloco JSON cercado válido).
- Todo prompt de fase que exige JSON deve incluir inline o schema exato do Contrato e os valores explícitos de `run_id`/`pass` para evitar retries de reparo.
- `03-questions.json`: `len(questions) <= 5`; se `status == "ready_for_spec"`, `len(questions) == 0`.
- `07-review.json`: Go força `verdict = "reject"` se existir qualquer defeito com `severity` em `{"blocker", "major"}`.
- Extensão de escopo: só defeitos `blocker`/`major` com `scope_extension` liberam arquivos fora do `CHANGE PLAN` (caminho relativo seguro, nunca `.koda/`/`AGENTS.md`, máx. 8 por run). A liberação é determinística em Go, cumulativa em `07-scope-extensions.json`, registrada em `06-gate1.json.scope_extensions` e válida no FIX_PASS, no Scope Guard, no resume e no PR.
- Reparo de JSON malformado: reparo determinístico em Go primeiro; depois máx. `max_json_repair_retries: 2`, enviando apenas o trecho a partir do último `START` (ou a cauda) + erro do parser Go + schema da skill de fase.

## Regras de Processo e Testes
- Implementar estritamente 1 milestone por sessão (`M1 -> M2 -> M3 -> M4 -> M5`).
- Validação obrigatória ao final de cada milestone: `go vet ./...`, `go test -race ./...` e `go build ./cmd/koda`.
- Testes assíncronos da FSM devem compartilhar `runID` de forma thread-safe e usar `core.autocrlf=false` em repositórios Git temporários.
