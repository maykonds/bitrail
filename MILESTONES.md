# KODA — Plano de Milestones Executável (M0–M5)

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
  - [ ] Interface `AgentRunner` com `Run(ctx, Request) (<-chan StreamEvent, <-chan Result)` e `CheckBinary`.
  - [ ] Montagem de argumentos a partir de `config.yaml` (papel `orchestrator`/`executor`, modo `read_only`/`execute`, `add_dir_flag`).
  - [ ] `SysProcAttr{Setpgid: true}` + kill de `-pgid` em cancelamento ou timeout (zero órfãos).
  - [ ] Parser de `stream-json` com fallback texto plano + `RunJSON[T]` com retry curto de reparo (máx. 2).
- **Aceite:** testes unitários com fake CLI (streaming, timeout, cancelamento sem órfãos, reparo de JSON malformado) + 1 teste real read-only via `-p`.

## M3 — GitOps, FSM Completa (Fases 1–8) e Modo Headless
- **Pacotes:** `internal/gitops`, `internal/orchestrator`, `cmd/koda` (`run`, `init-repo`).
- **Entregas:**
  - [ ] `gitops`: criação/limpeza de `git worktree`, `git diff`, Diff Scope Guard, criação de branch `<commit_type>/koda-<slug>`, commits atômicos (código + opcional `docs(koda)`), `git push` e `gh pr create` preenchido via `PR_TEMPLATE.md` (0 tokens).
  - [ ] `orchestrator`: FSM completa com canais de eventos e pausas humanas (`AWAITING_ANSWERS`, `AWAITING_SPEC_APPROVAL`, `AWAITING_DELIVERY_APPROVAL`), fast-path sem perguntas, Dual Gate, circuit breaker `max_fix_passes: 1 -> ESCALATED`, Fase 7 com Budget Guard (máx. 1 compactação) e Fase 8 (Delivery).
  - [ ] Subcomando `koda init-repo <project>`.
- **Aceite:** testes cobrindo todas as transições da FSM (happy path, fast-path, fix pass 1x, escalation, budget compaction, delivery) + 1 execução real ponta a ponta via `koda run`.

## M4 — TUI Bubble Tea (Estilo `lazygit` / `lazydocker`)
- **Pacotes:** `internal/tui`, `internal/tui/panes`, `internal/tui/modals`.
- **Entregas:**
  - [ ] Dependências: `bubbletea`, `lipgloss`, `bubbles`, `glamour`.
  - [ ] Layout 30/70 responsivo com `[1] Demandas`, `[2] Projetos (@)`, `[3] Agentes & Modelos` e painel direito com abas (`Resumo`, `Perguntas`, `Spec`, `Logs -p`, `Diff & PR`).
  - [ ] Modal `[n] Nova Demanda` com autocomplete `@projeto` em tempo real e override opcional de agente.
  - [ ] Integração assíncrona via `tea.Cmd` nos eventos da FSM e `Ctrl+C` seguro.
- **Aceite:** ciclo completo operado 100% pela TUI sem travamentos.

## M5 — Dogfooding e Calibração (Release v0.1.0)
- [ ] Rodar `koda init-repo` em 2 projetos reais de stacks distintas.
- [ ] Executar 3 demandas reais (bugfix single-repo, feature multi-repo `@projA @projB`, refactor validando Scope Guard).
- [ ] Calibrar prompts de fase e atualizar `.koda/` do próprio KODA antes da tag `v0.1.0`.

## DONE WHEN (MVP v0.1)
- [ ] `go vet ./...` e `go test -race ./...` retornam exit code 0 em todos os pacotes.
- [ ] Nenhuma chamada de agente entra em loop aberto (`max_fix_passes: 1` respeitado e testado).
- [ ] Uma demanda real multi-repo atravessa ponta a ponta pela TUI: `Nova Demanda (@proj) -> Pre-flight -> Discovery -> Perguntas -> Spec -> Worktree Execute -> Gate 1 + Blind Critic -> As-Built & .koda/ -> Branch + Commits + PR`.
