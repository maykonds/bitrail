# KODA — Regras e Invariantes

## Ordem de Prioridades (desempate estrito)
1. **Eficiência de tokens e determinismo:** pre-flight local em Go, chamadas `-p` *single-shot*, zero loops autônomos e entrega Git/PR com 0 tokens.
2. **Segurança e isolamento:** permissões `read-only` antes da execução, `git worktree` isolado por `@projeto`, Diff Scope Guard e aprovação humana explícita.
3. **Confiabilidade e auditabilidade:** FSM determinística em Go, handoff em disco (`~/.koda/runs/`), escrita atômica e contratos JSON validados.
4. **Ergonomia TUI:** interface responsiva estilo `lazygit`/`lazydocker`, 100% operável por teclado.

## Constraints Invioláveis
- **Zero loops autônomos abertos:** proibido `/goal` ou laços controlados por LLM. Limite rígido `max_fix_passes: 1` (falha persistente -> `ESCALATED`).
- **Desacoplamento Motor ↔ TUI:** `internal/orchestrator` NUNCA importa `bubbletea` ou `lipgloss`; comunicação exclusivamente por canais tipados (`<-chan Event`) e métodos de comando.
- **Zero processos órfãos:** subprocessos de CLI local rodam com `Setpgid: true` e são encerrados via kill do process group (`-pgid`) em cancelamento ou timeout.
- **Permissões por fase:** `Discovery`, `Spec`, `Critic` e `Init-Repo` sempre `read-only`. Escrita só em `Execute` (código no worktree) e `Consolidate` (`.koda/` no worktree).
- **Persistência atômica:** toda gravação em `~/.koda/` usa arquivo temporário no mesmo diretório + `os.Rename`.
- **Entrega Git/PR 100% determinística:** `internal/gitops` executa branch, commits, push, corpo do PR (`text/template`) e `gh pr create` com 0 tokens.
- **Anti-bloat de memória (Budget Guard):** `AGENTS.md <= 80`, `.koda/context.md <= 200`, `.koda/rules.md <= 150`, `.koda/decisions.md <= 200` linhas; `max_compaction_passes: 1`.

## Regras de Contratos JSON
- Delimitadores obrigatórios: `<<<KODA_JSON_START>>>` ... `<<<KODA_JSON_END>>>` (fallback: último bloco JSON cercado válido).
- `03-questions.json`: `len(questions) <= 5`; se `status == "ready_for_spec"`, `len(questions) == 0`.
- `07-review.json`: Go força `verdict = "reject"` se existir qualquer defeito com `severity` em `{"blocker", "major"}`.
- Reparo de JSON malformado: máx. `max_json_repair_retries: 2`, enviando apenas o trecho malformado + erro do parser Go.

## Regras de Processo
- Implementar estritamente 1 milestone por sessão (`M1 -> M2 -> M3 -> M4 -> M5`).
- Não acoplar Bubble Tea antes da FSM headless (`M1`–`M3`) estar verde.
- Validação obrigatória ao final de cada milestone: `go vet ./...` e `go test -race ./...`.
