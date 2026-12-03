# KODA — Knowledge-Oriented Dev Agent

TUI orquestradora em Go (Bubble Tea) que coordena agentes CLI locais (`claude`, `agy`, `codex`) em modo headless (`-p`), seguindo fluxo spec-driven com Blind Critic, memória arquitetural viva (`.koda/`) e entrega Git/PR determinística (0 tokens).

## Comandos Principais
- `go vet ./...` — análise estática obrigatória antes de encerrar qualquer milestone
- `go test -race ./...` — suíte de testes com race detector (obrigatória)
- `go build ./cmd/koda` — compila o binário único `koda`
- `koda init` — inicializa `~/.koda/` com templates padrão
- `koda preflight [--impact] "@projeto texto"` — executa pre-flight determinístico (< 500 ms, 0 tokens; `--impact` adiciona o mapa de impacto, fora do orçamento de 500 ms)
- `koda init --upgrade` — atualiza as skills do koda (`phases/`, `intent/`) no home, com `.bak` das alteradas

## Memória Arquitetural (`.koda/`)
Leia antes de alterar qualquer pacote:
- `.koda/context.md` — visão de pacotes, entrypoints, fronteiras e diretórios
- `.koda/rules.md` — prioridades, invariantes invioláveis e regras de execução
- `.koda/decisions.md` — ADRs ativos (ADR-001 a ADR-006)
- `.koda/specs/INDEX.md` — índice progressivo de Specs As-Built
- `MILESTONES.md` — plano incremental M0–M5 (executar 1 milestone por sessão)

## Regras Rápidas
- Nunca importar `bubbletea` ou `lipgloss` dentro de `internal/orchestrator`.
- Zero loops autônomos abertos (`max_fix_passes: 1`, `max_json_repair_retries: 2`, `max_compaction_passes: 1`).
- Toda escrita em `~/.koda/` deve ser atômica (arquivo temporário + `os.Rename`).
- Todo subprocesso de CLI local usa process group isolado (`Setpgid: true`) e kill de `-pgid`.
- Entrega Git/PR (branch, commits, push, `gh pr create`) é 100% determinística em `internal/gitops` (0 tokens).
