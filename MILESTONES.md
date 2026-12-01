# KODA — Plano de Milestones Executável (M0–M9)

## M0 — Bootstrap do Repositório KODA
- [x] Criar `AGENTS.md`, `CLAUDE.md`, `.koda/{context.md,rules.md,decisions.md,specs/INDEX.md}`, `MILESTONES.md` e `templates/` usando `KODA_BOOTSTRAP.md`.
- [x] Commit inicial: `chore(koda): bootstrap architecture, contracts and milestones (M0)`.

## M1 — Fundação, Config, Contracts, Skills, Store e Pre-flight
- **Pacotes:** `internal/config`, `internal/contracts`, `internal/skills`, `internal/preflight`, `internal/store`, `cmd/koda` (`init`, `preflight`).
- **Entregas:**
  - [x] `go.mod` + `gopkg.in/yaml.v3` + `//go:embed` dos templates para `koda init`.
  - [x] Load/validate/save atômico de `~/.koda/config.yaml` e `~/.koda/projects.yaml`.
  - [x] Structs Go dos Contratos B–F + extrator `<<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>` + validação de invariantes (`len(questions) <= 5`, `verdict` forçado para `reject` em `blocker`/`major`).
  - [x] `store`: criação de run `YYYY-MM-DD_NN-<slug>`, `meta.json`, escrita atômica (`tmp + rename`) e listagem ordenada.
  - [x] `skills`: composição das 4 camadas (`global -> stack -> project -> phase`).
  - [x] `preflight`: parser de `@([a-zA-Z0-9_-]+)`, coleta de `git status`, branch, `.koda/` do repo, `key_files` e árvore enxuta -> `01-context.md`.
- **Aceite:** `go vet ./...` e `go test -race ./...` verdes e `koda preflight "@projeto texto"` gera `01-context.md` em < 500 ms sem chamar LLM.

## M2 — AgentRunner, Adapters (`claude`, `agy`, `codex`) e Streaming
- **Pacotes:** `internal/agents`.
- **Entregas:**
  - [x] Interface `AgentRunner` com `Run(ctx, Request) (<-chan StreamEvent, <-chan Result)` e `CheckBinary`.
  - [x] Montagem de argumentos a partir de `config.yaml` (papel `orchestrator`/`executor`, modo `read_only`/`execute`, `add_dir_flag`).
  - [x] `SysProcAttr{Setpgid: true}` + kill de `-pgid` em cancelamento ou timeout (zero órfãos).
  - [x] Parser de `stream-json` com fallback texto plano + `RunJSON[T]` com retry curto de reparo (máx. 2).
- **Aceite:** testes unitários com fake CLI (streaming, timeout, cancelamento sem órfãos, reparo de JSON malformado) + 1 teste real read-only via `-p`.

## M3 — GitOps, FSM Completa (Fases 1–8) e Modo Headless
- **Pacotes:** `internal/gitops`, `internal/orchestrator`, `cmd/koda` (`run`, `init-repo`).
- **Entregas:**
  - [x] `gitops`: criação/limpeza de `git worktree`, `git diff`, Diff Scope Guard, criação de branch `<commit_type>/koda-<slug>`, commits atômicos (código + opcional `docs(koda)`), `git push` e `gh pr create` preenchido via `PR_TEMPLATE.md` (0 tokens).
  - [x] `orchestrator`: FSM completa com canais de eventos e pausas humanas (`AWAITING_ANSWERS`, `AWAITING_SPEC_APPROVAL`, `AWAITING_DELIVERY_APPROVAL`), fast-path sem perguntas, Dual Gate, circuit breaker `max_fix_passes: 1 -> ESCALATED`, Fase 7 com Budget Guard (máx. 1 compactação) e Fase 8 (Delivery).
  - [x] Subcomando `koda init-repo <project>`.
- **Aceite:** testes cobrindo todas as transições da FSM (happy path, fast-path, fix pass 1x, escalation, budget compaction, delivery) + 1 execução real ponta a ponta via `koda run`.

## M4 — TUI Bubble Tea (Estilo `lazygit` / `lazydocker`)
- **Pacotes:** `internal/tui`, `internal/tui/panes`, `internal/tui/modals`.
- **Entregas:**
  - [x] Dependências: `bubbletea`, `lipgloss`, `bubbles`, `glamour`.
  - [x] Layout 30/70 responsivo com `[1] Demandas`, `[2] Projetos (@)`, `[3] Agentes & Modelos` e painel direito com abas (`Resumo`, `Perguntas`, `Spec`, `Logs -p`, `Diff & PR`).
  - [x] Modal `[n] Nova Demanda` com autocomplete `@projeto` em tempo real e override opcional de agente.
  - [x] Integração assíncrona via `tea.Cmd` nos eventos da FSM e `Ctrl+C` seguro.
- **Aceite:** ciclo completo operado 100% pela TUI sem travamentos.

## M5 — Dogfooding e Calibração (Release v0.1.0)
- [x] Rodar `koda init-repo` em 2 projetos reais de stacks distintas.
- [x] Executar 3 demandas reais (bugfix single-repo, feature multi-repo `@projA @projB`, refactor validando Scope Guard).
- [x] Calibrar prompts de fase e atualizar `.koda/` do próprio KODA antes da tag `v0.1.0`.

## M6 — Correções Rápidas de Robustez
- **Pacotes:** `internal/agents`, `internal/contracts`, `internal/orchestrator`, `internal/config`, `internal/skills`, `internal/tui`.
- **Entregas:**
  - [x] B1 — Check runner do Gate 1 em process group isolado, `guardrails.check_timeout_seconds` (default 600) e saída limitada à cauda (`MaxTailBytes`).
  - [x] B2 — Leitor de stdout/stderr que nunca para de drenar (linhas > 4 MiB truncadas, erro de leitura registrado em `Result.Stderr`).
  - [x] B3 — TUI aplica todos os eventos finais da run e finaliza só após `events` fechado **e** `done` recebido.
  - [x] A3 — Reparo determinístico de JSON antes do LLM, excerpt a partir do último `START` (ou cauda) e `SchemaHint` da skill de fase.
- **Aceite:** `gofmt -l` vazio, `go vet ./...`, `go test -race ./...` e `go build ./cmd/koda` verdes.

## M7 — Economia de Tokens
- **Ordem:** A6 → D1 → A1 → A2 → A4 → A5 → A7.
- **Entregas:**
  - [x] A6 — Telemetria de custo por fase (`agents.Result.Usage`, `RunMeta.Usage`, evento para a TUI).
  - [x] D1 — Refatorar `runLoop` em métodos por fase com `runState` e `resolveResumePoint` (sem `goto`); prompts em `prompts.go`.
  - [x] A1 — Discovery/Spec compõem só a camada de fase quando o prompt já contém `01-context.md`.
  - [x] A2 — FIX_PASS reexecuta só projetos com falha, com prompt restrito às falhas do projeto.
  - [x] A4 — Diff com orçamento (`guardrails.diff_budget`, `diff_exclude_globs`) para Critic/Consolidate, reutilizado entre fases.
  - [x] A5 — Árvore do preflight via `git ls-files` em BFS com teto por diretório; `git status` limitado.
  - [x] A7 — Budget Guard com 1 chamada para todos os projetos.
- **Aceite:** comportamento da FSM idêntico nos testes existentes + testes novos por item.

## M8 — Desempenho da TUI e Backpressure
- **Entregas:**
  - [x] C1 — Aba Logs com cache incremental de wrap e ring buffer único.
  - [x] C2 — Cache de artefatos por `runID` + `mtime`, leitura via `tea.Cmd`, `ListRuns` só no init/refresh.
  - [x] C3 — Trabalho por frame (spinner só com run ativa, caches de render/estilos, layout em `SetSize`, glamour por largura).
  - [x] B4 — Coalescência de `EventAgentStream` no orchestrator (~50 ms / ~4 KB) sem reordenar eventos de estado.
- **Aceite:** saída renderizada idêntica byte a byte nos testes existentes.

## M9 — Limpeza e Paralelismo de Checks
- **Entregas:**
  - [x] D2 — Deduplicação e remoção de código morto na TUI + `panes/left_test.go`.
  - [x] D3 — Gate 1 paralelo por projeto (`guardrails.gate1_parallelism`, máx. 4) com relatório em ordem determinística.
- **Aceite:** `-race` verde; 2 projetos com `sleep 1` < 1,8 s; ordem do `06-gate1.json` estável.

## M10 — Demandas Simultâneas
- **Entregas:**
  - [x] Run id atômico (`os.Mkdir` exclusivo) e snapshot de `config`/`projects` por run.
  - [x] `KeyedLocks`: git do repositório original e Gate 1 por projeto serializados entre runs; branch única na entrega.
  - [x] TUI multi-run: `runSlot` por run, fila FIFO (`guardrails.max_concurrent_runs`, padrão 3), logs ao vivo por run, badges de checkpoint/escalada, decisões na run selecionada, Ctrl+C por run.
- **Aceite:** `-race` verde; 2 runs ativas + 1 na fila; checks do mesmo projeto nunca sobrepostos entre runs; aprovação vai para a run selecionada.

## M11 — Resume Gate-First, Isolamento de `scope_exempt` e Hardening
- **Entregas:**
  - [x] Filosofia central adicionada em `README.md`.
  - [x] Resume pula `EXECUTE` se Gate 1 já passou ou passa ao revalidar em Go (0 tokens); pula projetos sem falha atribuída no Pass 1 de resume.
  - [x] `DiffOptions.HiddenGlobs` oculta `scope_exempt` do `--stat` e do diff do Blind Critic.
  - [x] Hardening: removido `--dangerously-skip-permissions` de `agy.modes.read_only`, `AddDirs` + guarda determinística anti-mutação no Blind Critic, `-c core.hooksPath=/dev/null` em `CreateWorktree`, `SanitizeEnv` nos subprocessos.

## M12 — Perfis `INSPECT` e `FAST` (Opção 2)
- **Entregas:**
  - [x] Perfil `INSPECT` (1 chamada read-only → `02-report.md` → `DONE`, zero worktrees, guarda anti-mutação).
  - [x] Perfil `FAST` Opção 2 (1 chamada `Execute` + Gate 1 + promoção automática para Blind Critic em `fast_max_changed_files`/`high_risk_globs`/multi-repo + Consolidate determinístico em Go).
  - [x] CLI `--profile inspect|fast|standard|strict` e seletor `Ctrl+P` no modal `[n] Nova Demanda`.

## M13 — Telemetry Ledger (`usage-ledger.jsonl`) e `koda stats`
- **Entregas:**
  - [x] Captura de `modelUsage`, `tool_calls`, `reasoning_tokens`, `prompt_bytes` e `telemetry_status` (`observed` | `partial` | `unavailable`).
  - [x] `usage-ledger.jsonl` atômico por invocação + `PhaseUsage.FreshTokens()` separando tokens novos de `cache_read`.
  - [x] Subcomando offline `koda stats [run_id]` (0 tokens), agrupado estritamente por provedor.

## M14 — Context Compiler, Compactação de Prompts e Consolidate Determinístico-First
- **Entregas:**
  - [x] `01-context-manifest.json` (fonte, projeto, SHA-256, bytes, motivo, prioridade, truncamento).
  - [x] `CompactContextForSpec` (omite `Key Files` e `Árvore Enxuta` já sintetizados em `02-discovery.md`) e `compactGate1ForPrompt` (remove `output_tail` de checks aprovados).
  - [x] `guardrails.consolidate_mode` (`auto` | `always_llm` | `deterministic`) e carimbo de proveniência `<!-- source: <run_id> -->` em `.koda/`.

## M15 — Execution Budget Guards
- **Entregas:**
  - [x] `guardrails.execution_budgets` (`max_prompt_bytes`, `max_cli_calls_per_run`, `max_cost_usd_per_run`, `on_exceed: escalate | abort`).
  - [x] Checagem preventiva antes de cada invocação CLI + `--max-budget-usd` nativo no `claude`.

## M16 — Roteamento por Fase/Modelo/Effort e `AdapterCapabilities`
- **Entregas:**
  - [x] `phase_overrides` (`provider`, `model`, `effort`, `timeout_seconds`) retrocompatível com `phase_routing`.
  - [x] `CapabilitiesForBinary` (`--effort`, `--no-session-persistence`, `--ephemeral`, `--max-budget-usd`, `--json-schema`/`--output-schema`).

## M17 — Native Structured Output (`--json-schema` / `--output-schema`)
- **Entregas:**
  - [x] JSON Schemas dos Contratos C, D e E (`Spec`, `Blind Critic`, `Consolidate`) com `guardrails.use_native_json_schema`.
  - [x] Suporte nativo em `claude`, `agy` e `codex` (arquivo temporário para `--output-schema`) mantendo `contracts.ParseJSON` e fallback determinístico.

## M18 — Benchmark Passivo (`koda bench report`)
- **Entregas:**
  - [x] `internal/bench`: métricas empíricas offline (0 tokens) por provedor (`First-Pass`, `Fix-Pass`, `Invalid JSON`, `Resumes/Run`, `Fresh Tokens/Accepted Run`, `Cache Read`, `Cost USD`).
  - [x] Subcomando `koda bench report [--json]`.

## M19 — Evolução da TUI
- **Entregas:**
  - [x] Card de Resumo exibe perfil ativo (`Perfil: ...`) e separa explicitamente tokens novos (`novos`) de `cache` em `FormatUsageLine`.

## M20 — Intent Engineering (Etapa 1: Universal Intent Compiler Skill)
- **Entregas:**
  - [x] Skill universal versionada `templates/skills/intent/intent-compiler.md` (`v1.0.0`), embarcada no binário e instalada em `~/.koda/skills/intent/` (nunca auto-injetada nas fases existentes).
  - [x] `skills.Composer.ComposeExplicit` para carregamento explícito sem infraestrutura paralela.
  - [x] Suíte de avaliação em `evals/intent/` (`rubric.md`, `fixtures.yaml` casos A–H, `CHANGELOG.md`) com validação determinística em Go.
  - [x] Subcomando experimental isolado `koda intent` (1 chamada read-only, sem iniciar `koda run` nem alterar repositórios).
- **Checkpoint (Etapa 1 → Etapa 2):** validar a skill em demandas reais com telemetria passiva (`koda stats` / `koda bench report`) antes de aprovar M21–M22.

## M21–M22 — Intent Compiler Engine (`IntentIR` + Policy/FSM Integration — Etapa 2)
- [x] M21 — Contrato estruturado `IntentIR` (`00-intent.json`), `IntentIRJSONSchema`, projeções focadas (`ProjectForDiscovery`, `ProjectForSpec`), `NormalizeIntentDirect` (0 tokens) e `ResolveEffectivePolicy` em Go (impede ampliação de permissões e downgrade inseguro).
- [x] M22 — Integração na FSM (`runIntentNormalization`, `00-policy.json`, modos `direct` padrão 0-tokens / `compile` / `deep`, projeções em Discovery/Spec) e flag `--intent-mode` em `koda run`.

## DONE WHEN (MVP v0.1)
- [x] `go vet ./...` e `go test -race ./...` retornam exit code 0 em todos os pacotes.
- [x] Nenhuma chamada de agente entra em loop aberto (`max_fix_passes: 1` respeitado e testado).
- [x] Uma demanda real multi-repo atravessa ponta a ponta pela TUI: `Nova Demanda (@proj) -> Pre-flight -> Discovery -> Perguntas -> Spec -> Worktree Execute -> Gate 1 + Blind Critic -> As-Built & .koda/ -> Branch + Commits + PR`.
