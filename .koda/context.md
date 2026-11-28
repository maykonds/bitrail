# KODA — Contexto Arquitetural

## Objetivo (MVP v0.1)
Construir o **KODA**, binário Go único (`Go 1.22+`) com TUI estilo `lazygit`/`lazydocker` (Bubble Tea) que orquestra agentes CLI locais (`claude`, `agy`, `codex`) via `-p` *single-shot*, handoff versionado em disco (`~/.koda/runs/`), verificação por Dual Gate (determinístico + Blind Critic), memória viva `.koda/` nos repos-alvo e entrega Git/PR determinística.

## Estrutura do Repositório
- `cmd/koda/main.go`: entrypoint CLI (`(default TUI)`, `init`, `preflight`, `run`, `init-repo`).
- `internal/config`: load, validação e save atômico de `~/.koda/config.yaml` e `~/.koda/projects.yaml`.
- `internal/contracts`: structs Go dos Contratos A–F, extrator `<<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>`, validação de invariantes e renderização de `05-spec.md`.
- `internal/skills`: compositor de 4 camadas (`global -> stack -> project -> phase`).
- `internal/preflight`: parser `@([a-zA-Z0-9_-]+)`, coleta determinística (`git status`, branch, `.koda/`, `key_files`, árvore enxuta) -> `01-context.md`.
- `internal/store`: gestão de `~/.koda/runs/YYYY-MM-DD_NN-<slug>/`, `meta.json`, escrita atômica (`tmp + rename`) e listagem ordenada.
- `internal/agents`: interface `AgentRunner`, adapters (`claude`, `agy`, `codex`), streaming `stream-json` e `RunJSON[T]` com reparo curto.
- `internal/gitops`: `git worktree`, diff, Diff Scope Guard, branches, commits atômicos, `git push` e `gh pr create` (0 tokens).
- `internal/orchestrator`: FSM determinística (Fases 1–8), circuit breakers e Budget Guard.
- `internal/tui`: root model Bubble Tea (`app.go`, `keymap.go`, `panes/`, `modals/`).
- `templates/`: arquivos embeddados via `//go:embed` para `koda init` (`config.yaml`, `projects.yaml`, `repo-koda/PR_TEMPLATE.md`, `skills/`).

## Workspace Local (`~/.koda/`)
- `config.yaml`, `projects.yaml`, `skills/`, `worktrees/<run_id>/<project>`, `runs/YYYY-MM-DD_NN-<slug>/`.
- Artefatos por run: `meta.json`, `01-context.md`, `02-discovery.md`, `03-questions.json`, `04-answers.json`, `05-spec.json`, `05-spec.md`, `06-execution.log`, `06-gate1.json`, `07-review.json`, `08-consolidation.json`, `09-delivery.json`.

## Fluxo FSM (Fases 1–8)
1. `PREFLIGHT` (Go, 0 tokens) -> `01-context.md`
2. `DISCOVERY` (Orquestrador, read-only) -> `02-discovery.md` + `03-questions.json`
3. `AWAITING_ANSWERS` (Humano) -> `04-answers.json` (pulado se `ready_for_spec`)
4. `SPEC` (Orquestrador, read-only) -> `05-spec.json` + `05-spec.md` -> `AWAITING_SPEC_APPROVAL`
5. `EXECUTE` (Executor em `git worktree`, ordem = `execution_order`) -> `06-execution.log`
6. `GATE 1` (Go checks + Diff Scope Guard -> `06-gate1.json`) + `GATE 2` (Blind Critic -> `07-review.json`); falha -> máx 1 `FIX_PASS` -> `ESCALATED`
7. `CONSOLIDATE` (Orquestrador: Spec As-Built + `.koda/` + Budget Guard máx 1 compactação) -> `08-consolidation.json`
8. `AWAITING_DELIVERY_APPROVAL` -> `DELIVERY` (Go, 0 tokens) -> `09-delivery.json` -> `DONE`

## CLIs Suportados (Orquestrador / Executor)
- `claude`: `opus` / `sonnet`
- `agy`: `neon` / `hydrogen`
- `codex`: `gpt-astra` / `sol`

## Fronteiras e Non-Goals (v0.1)
- Sem SDK próprio de LLM, sem parser de diff customizado, sem servidor MCP.
- Sem execução paralela de múltiplas demandas; sem roteamento híbrido entre provedores distintos na mesma demanda.
- Foco inicial Linux x64 (sem acoplamento Windows-only); `preflight` < 500 ms (0 chamadas LLM).
