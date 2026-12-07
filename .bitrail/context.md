# BitRail — Contexto Arquitetural

## Objetivo (MVP v0.1.0)
Construir o **BitRail**, binário Go único (`Go 1.22+`) com TUI estilo `lazygit`/`lazydocker` (Bubble Tea) que orquestra agentes CLI locais (`claude`, `agy`, `codex`) via `-p` *single-shot*, handoff versionado em disco (`~/.bitrail/runs/`), verificação por Dual Gate (determinístico + Blind Critic), memória viva `.bitrail/` nos repos-alvo e entrega Git/PR determinística.

## Estrutura do Repositório
- `cmd/bitrail/main.go`: entrypoint CLI (`(default TUI)`, `tui`, `init`, `preflight`, `run`, `init-repo`).
- `internal/config`: load, validação e save atômico de `~/.bitrail/config.yaml` (incluindo `delivery.pr_provider`, `gitea_hosts`, `gh_binary`, `tea_binary`, `guardrails.max_discovery_rounds`, `guardrails.legacy.{max_plan_files,max_areas}`) e `~/.bitrail/projects.yaml` (incluindo `maturity: modern|legacy` e `pr_provider` por projeto) + `InitHome`.
- `internal/contracts`: structs Go dos Contratos A–G (incluindo Contrato B v2 `impact_map`/`assumptions`, Contrato C `characterization[]`/`done_when` verificável e Contrato D `characterization`) + `InitRepoReport` + `CompactionReport`, extrator de marcadores BitRail JSON, validação de invariantes e renderização de `05-spec.md`.
- `internal/skills`: compositor de 4 camadas (`global -> stack -> project -> phase`).
- `internal/preflight`: mapa de impacto (`impact.go`, M24) e memória por área (`areas.go`: `.bitrail/areas/*.md` com `paths:`); parser `@([a-zA-Z0-9_-]+)`, coleta determinística (`git status`, branch, `.bitrail/`, `key_files`, árvore enxuta) -> `01-context.md` (< 500 ms, 0 tokens).
- `internal/store`: gestão de `~/.bitrail/runs/YYYY-MM-DD_NN-<slug>/`, `meta.json`, escrita atômica (`tmp + rename`) e listagem ordenada.
- `internal/agents`: interface `AgentRunner`, adapters (`claude`, `agy`, `codex`), isolamento de process group (`proc_unix.go` `Setpgid: true` / `proc_windows.go` Job Object), streaming `stream-json` e `RunJSON[T]` com reparo curto (máx. 2).
- `internal/gitops`: `git worktree`, symlinks de path deps externas no run dir (`pathdeps.go`), diff, Diff Scope Guard, resolução de PR provider (`prprovider.go`: `gh`/`tea`/`auto` por host de `origin` + `gitea_hosts` + `exec.LookPath`), branches `<commit_type>/bitrail-<slug>`, commits atômicos (código + `docs(bitrail)`), `git push` e abertura de PR (`gh`/`tea`) via `text/template` (0 tokens).
- `internal/orchestrator`: FSM determinística (Fases 1–8, com até 2 rodadas de Discovery e política legado em `legacy.go`) com um método por fase em `phases.go` (`runState` + `resolveResumePoint`), prompts em `prompts.go`, FIX_PASS por projeto (`fixpass.go`), circuit breakers (`max_fix_passes: 1`), `InitRepo`, `ApplyConsolidation` e Budget Guard (1 chamada por run, `max_compaction_passes: 1`).
- `internal/tui`: root model Bubble Tea (`app.go`, `keymap.go`, `panes/`, `modals/`) desacoplado do motor via `tea.Cmd` e canais tipados.
- `templates/`: arquivos embeddados via `//go:embed` para `bitrail init` (`config.yaml`, `projects.yaml`, `repo-bitrail/PR_TEMPLATE.md`, `skills/global/base.md`, `skills/phases/*.md` com schemas JSON calibrados).

## Workspace Local (`~/.bitrail/`)
- `config.yaml`, `projects.yaml`, `skills/`, `repo-bitrail/PR_TEMPLATE.md`, `worktrees/<run_id>/<project>`, `runs/YYYY-MM-DD_NN-<slug>/`.
- Artefatos por run: `meta.json`, `01-context.md`, `02-discovery.md`, `03-questions.json`, `04-answers.json`, `05-spec.json`, `05-spec.md`, `06-execution.log`, `06-gate1.json`, `07-review.json`, `07-scope-extensions.json` (opcional), `08-consolidation.json`, `09-delivery.json`.
- `01-impact.json` / `01-impact.md` (M24, quando `guardrails.impact` ativo); cache em `~/.bitrail/cache/impact/<proj>/<head>-<n>.json`.
- Artefatos extras de follow-up (M23): `00-feedback.md` (relato + anexos), `00-followup.json` (base por repo), `05-delta-spec.json` (Contrato G).

## Fluxo FSM (Fases 1–8)
1. `PREFLIGHT` (Go, 0 tokens) -> `01-context.md`
2. `DISCOVERY` (Orquestrador, read-only) -> `02-discovery.md` + `03-questions.json`
3. `AWAITING_ANSWERS` (Humano) -> `04-answers.json` (pulado se `ready_for_spec`)
4. `SPEC` (Orquestrador, read-only) -> `05-spec.json` + `05-spec.md` -> `AWAITING_SPEC_APPROVAL`
5. `EXECUTE` (Executor em `git worktree`, ordem = `execution_order`) -> `06-execution.log`
6. `GATE 1` (Go checks + Diff Scope Guard -> `06-gate1.json`) + `GATE 2` (Blind Critic -> `07-review.json`); falha -> máx 1 `FIX_PASS` -> `ESCALATED`
7. `CONSOLIDATE` (Orquestrador: Spec As-Built + `.bitrail/` + Budget Guard máx 1 compactação) -> `08-consolidation.json`
8. `AWAITING_DELIVERY_APPROVAL` -> `DELIVERY` (Go, 0 tokens) -> `09-delivery.json` -> `DONE`

## Fluxo de Follow-up (M23, `bitrail followup` / tecla `f`)
`DONE` (pai) -> `StartFollowup` (`ResolveFollowupBase`, Go) -> `PREFLIGHT` delta (`01-context.md` com spec compacta do pai + relato) -> `TRIAGE` (read-only, `05-delta-spec.json` -> `05-spec.json` sintética) -> `AWAITING_SPEC_APPROVAL` -> `EXECUTE`/`GATE1`/`CRITIC` -> `CONSOLIDATE` (Go) -> `DELIVERY` (mesma branch ou branch nova). Código em `internal/orchestrator/followup.go`.

## CLIs Suportados (Orquestrador / Executor)
- `claude`: `opus` / `sonnet`
- `agy`: `neon` / `hydrogen`
- `codex`: `gpt-astra` / `sol`

## Fronteiras e Non-Goals (v0.1.0)
- Sem SDK próprio de LLM, sem parser de diff customizado, sem servidor MCP.
- Demandas simultâneas na TUI até `guardrails.max_concurrent_runs` (padrão 3; excedentes em fila FIFO; 1 sem `use_git_worktree`). Sem roteamento híbrido entre provedores distintos na mesma demanda.
- Suporte cross-platform Linux/macOS/Windows para isolamento de processos e `ShellCheckRunner`; `preflight` < 500 ms (0 chamadas LLM).
