# BitRail — Plano de Milestones Executável (M0–M26)

## M0 — Bootstrap do Repositório BitRail
- [x] Criar `AGENTS.md`, `CLAUDE.md`, `.bitrail/{context.md,rules.md,decisions.md,specs/INDEX.md}`, `MILESTONES.md` e `templates/` usando `BitRail_BOOTSTRAP.md`.
- [x] Commit inicial: `chore(koda): bootstrap architecture, contracts and milestones (M0)`.

## M1 — Fundação, Config, Contracts, Skills, Store e Pre-flight
- **Pacotes:** `internal/config`, `internal/contracts`, `internal/skills`, `internal/preflight`, `internal/store`, `cmd/bitrail` (`init`, `preflight`).
- **Entregas:**
  - [x] `go.mod` + `gopkg.in/yaml.v3` + `//go:embed` dos templates para `bitrail init`.
  - [x] Load/validate/save atômico de `~/.bitrail/config.yaml` e `~/.bitrail/projects.yaml`.
  - [x] Structs Go dos Contratos B–F + extrator `<<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>` + validação de invariantes (`len(questions) <= 5`, `verdict` forçado para `reject` em `blocker`/`major`).
  - [x] `store`: criação de run `YYYY-MM-DD_NN-<slug>`, `meta.json`, escrita atômica (`tmp + rename`) e listagem ordenada.
  - [x] `skills`: composição das 4 camadas (`global -> stack -> project -> phase`).
  - [x] `preflight`: parser de `@([a-zA-Z0-9_-]+)`, coleta de `git status`, branch, `.bitrail/` do repo, `key_files` e árvore enxuta -> `01-context.md`.
- **Aceite:** `go vet ./...` e `go test -race ./...` verdes e `bitrail preflight "@projeto texto"` gera `01-context.md` em < 500 ms sem chamar LLM.

## M2 — AgentRunner, Adapters (`claude`, `agy`, `codex`) e Streaming
- **Pacotes:** `internal/agents`.
- **Entregas:**
  - [x] Interface `AgentRunner` com `Run(ctx, Request) (<-chan StreamEvent, <-chan Result)` e `CheckBinary`.
  - [x] Montagem de argumentos a partir de `config.yaml` (papel `orchestrator`/`executor`, modo `read_only`/`execute`, `add_dir_flag`).
  - [x] `SysProcAttr{Setpgid: true}` + kill de `-pgid` em cancelamento ou timeout (zero órfãos).
  - [x] Parser de `stream-json` com fallback texto plano + `RunJSON[T]` com retry curto de reparo (máx. 2).
- **Aceite:** testes unitários com fake CLI (streaming, timeout, cancelamento sem órfãos, reparo de JSON malformado) + 1 teste real read-only via `-p`.

## M3 — GitOps, FSM Completa (Fases 1–8) e Modo Headless
- **Pacotes:** `internal/gitops`, `internal/orchestrator`, `cmd/bitrail` (`run`, `init-repo`).
- **Entregas:**
  - [x] `gitops`: criação/limpeza de `git worktree`, `git diff`, Diff Scope Guard, criação de branch `<commit_type>/bitrail-<slug>`, commits atômicos (código + opcional `docs(bitrail)`), `git push` e `gh pr create` preenchido via `PR_TEMPLATE.md` (0 tokens).
  - [x] `orchestrator`: FSM completa com canais de eventos e pausas humanas (`AWAITING_ANSWERS`, `AWAITING_SPEC_APPROVAL`, `AWAITING_DELIVERY_APPROVAL`), fast-path sem perguntas, Dual Gate, circuit breaker `max_fix_passes: 1 -> ESCALATED`, Fase 7 com Budget Guard (máx. 1 compactação) e Fase 8 (Delivery).
  - [x] Subcomando `bitrail init-repo <project>`.
- **Aceite:** testes cobrindo todas as transições da FSM (happy path, fast-path, fix pass 1x, escalation, budget compaction, delivery) + 1 execução real ponta a ponta via `bitrail run`.

## M4 — TUI Bubble Tea (Estilo `lazygit` / `lazydocker`)
- **Pacotes:** `internal/tui`, `internal/tui/panes`, `internal/tui/modals`.
- **Entregas:**
  - [x] Dependências: `bubbletea`, `lipgloss`, `bubbles`, `glamour`.
  - [x] Layout 30/70 responsivo com `[1] Demandas`, `[2] Projetos (@)`, `[3] Agentes & Modelos` e painel direito com abas (`Resumo`, `Perguntas`, `Spec`, `Logs -p`, `Diff & PR`).
  - [x] Modal `[n] Nova Demanda` com autocomplete `@projeto` em tempo real e override opcional de agente.
  - [x] Integração assíncrona via `tea.Cmd` nos eventos da FSM e `Ctrl+C` seguro.
- **Aceite:** ciclo completo operado 100% pela TUI sem travamentos.

## M5 — Dogfooding e Calibração (Release v0.1.0)
- [x] Rodar `bitrail init-repo` em 2 projetos reais de stacks distintas.
- [x] Executar 3 demandas reais (bugfix single-repo, feature multi-repo `@projA @projB`, refactor validando Scope Guard).
- [x] Calibrar prompts de fase e atualizar `.bitrail/` do próprio BitRail antes da tag `v0.1.0`.

## M6 — Correções Rápidas de Robustez
- **Pacotes:** `internal/agents`, `internal/contracts`, `internal/orchestrator`, `internal/config`, `internal/skills`, `internal/tui`.
- **Entregas:**
  - [x] B1 — Check runner do Gate 1 em process group isolado, `guardrails.check_timeout_seconds` (default 600) e saída limitada à cauda (`MaxTailBytes`).
  - [x] B2 — Leitor de stdout/stderr que nunca para de drenar (linhas > 4 MiB truncadas, erro de leitura registrado em `Result.Stderr`).
  - [x] B3 — TUI aplica todos os eventos finais da run e finaliza só após `events` fechado **e** `done` recebido.
  - [x] A3 — Reparo determinístico de JSON antes do LLM, excerpt a partir do último `START` (ou cauda) e `SchemaHint` da skill de fase.
- **Aceite:** `gofmt -l` vazio, `go vet ./...`, `go test -race ./...` e `go build ./cmd/bitrail` verdes.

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

## M13 — Telemetry Ledger (`usage-ledger.jsonl`) e `bitrail stats`
- **Entregas:**
  - [x] Captura de `modelUsage`, `tool_calls`, `reasoning_tokens`, `prompt_bytes` e `telemetry_status` (`observed` | `partial` | `unavailable`).
  - [x] `usage-ledger.jsonl` atômico por invocação + `PhaseUsage.FreshTokens()` separando tokens novos de `cache_read`.
  - [x] Subcomando offline `bitrail stats [run_id]` (0 tokens), agrupado estritamente por provedor.

## M14 — Context Compiler, Compactação de Prompts e Consolidate Determinístico-First
- **Entregas:**
  - [x] `01-context-manifest.json` (fonte, projeto, SHA-256, bytes, motivo, prioridade, truncamento).
  - [x] `CompactContextForSpec` (omite `Key Files` e `Árvore Enxuta` já sintetizados em `02-discovery.md`) e `compactGate1ForPrompt` (remove `output_tail` de checks aprovados).
  - [x] `guardrails.consolidate_mode` (`auto` | `always_llm` | `deterministic`) e carimbo de proveniência `<!-- source: <run_id> -->` em `.bitrail/`.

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

## M18 — Benchmark Passivo (`bitrail bench report`)
- **Entregas:**
  - [x] `internal/bench`: métricas empíricas offline (0 tokens) por provedor (`First-Pass`, `Fix-Pass`, `Invalid JSON`, `Resumes/Run`, `Fresh Tokens/Accepted Run`, `Cache Read`, `Cost USD`).
  - [x] Subcomando `bitrail bench report [--json]`.

## M19 — Evolução da TUI
- **Entregas:**
  - [x] Card de Resumo exibe perfil ativo (`Perfil: ...`) e separa explicitamente tokens novos (`novos`) de `cache` em `FormatUsageLine`.

## M20 — Intent Engineering (Etapa 1: Universal Intent Compiler Skill)
- **Entregas:**
  - [x] Skill universal versionada `templates/skills/intent/intent-compiler.md` (`v1.0.0`), embarcada no binário e instalada em `~/.bitrail/skills/intent/` (nunca auto-injetada nas fases existentes).
  - [x] `skills.Composer.ComposeExplicit` para carregamento explícito sem infraestrutura paralela.
  - [x] Suíte de avaliação em `evals/intent/` (`rubric.md`, `fixtures.yaml` casos A–H, `CHANGELOG.md`) com validação determinística em Go.
  - [x] Subcomando experimental isolado `bitrail intent` (1 chamada read-only, sem iniciar `bitrail run` nem alterar repositórios).
- **Checkpoint (Etapa 1 → Etapa 2):** validar a skill em demandas reais com telemetria passiva (`bitrail stats` / `bitrail bench report`) antes de aprovar M21–M22.

## M21–M22 — Intent Compiler Engine (`IntentIR` + Policy/FSM Integration — Etapa 2)
- [x] M21 — Contrato estruturado `IntentIR` (`00-intent.json`), `IntentIRJSONSchema`, projeções focadas (`ProjectForDiscovery`, `ProjectForSpec`), `NormalizeIntentDirect` (0 tokens) e `ResolveEffectivePolicy` em Go (impede ampliação de permissões e downgrade inseguro).
- [x] M22 — Integração na FSM (`runIntentNormalization`, `00-policy.json`, modos `direct` padrão 0-tokens / `compile` / `deep`, projeções em Discovery/Spec) e flag `--intent-mode` em `bitrail run`.

## M23 — Run de Ajuste Pós-Entrega (Follow-up)
- **Pacotes:** `internal/store`, `internal/contracts`, `internal/orchestrator`, `internal/gitops`, `internal/bench`, `internal/tui`, `cmd/bitrail`, `templates/skills/phases/triage.md`.
- **Princípio:** ajuste = run filha nova (`kind: followup`, `parent_run_id`); a run pai `DONE` nunca é reaberta nem alterada (ADR-002). Todo follow-up é iniciado por humano (compatível com ADR-004).
- **Entregas:**
  - [x] `RunMeta`: `kind`, `parent_run_id`, `chain_root_id`, `followup_seq`; `Store.CreateFollowupRun` com id `<data>_NN-<slug-raiz>-fu<seq>`.
  - [x] `ResolveFollowupBase` (Go, 0 tokens) -> `00-followup.json` por repo, calculado ANTES de alocar a run (recusa não deixa run órfã):
    - pai não `DONE`, `discard` ou sem `09-delivery.json` -> recusa;
    - branch não mergeada -> `update_branch` no tip; se `pushed`, `git fetch` e remoto == local (divergiu -> erro); branch em uso em outro worktree -> erro;
    - branch já mergeada -> `new_branch` a partir da default (`<type>/bitrail-<slug>-fu<seq>` + PR novo).
  - [x] `00-feedback.md`: relato + anexos `--attach` (máx. 5, cauda de 64 KiB cada; constante, não guardrail).
  - [x] Preflight delta (0 tokens) -> `01-context.md`: spec do pai compacta, estado entregue por repo, `diff --stat` dos commits do pai, checks e relato. Worktrees de todos os repos entregues já no código ENTREGUE para a triagem ler.
  - [x] Fase `TRIAGE` (1 chamada read-only, schema nativo, guarda anti-mutação) -> Contrato G `05-delta-spec.json` (`questions` <= 3; sem `out_of_scope` separado: `new_scope` é um `kind`). `new_scope` nunca executa (vira `non_goals`); zero itens executáveis -> `DONE` sem execução e worktrees removidos.
  - [x] Aprovação reutiliza `AWAITING_SPEC_APPROVAL` (aprovar / revisar / cancelar, sem estado novo na TUI); perfil `fast` aprova sozinho sem perguntas e <= `fast_max_changed_files`.
  - [x] `DeltaSpec.ToSpec` (Go): ChangePlan = arquivos dos itens (merge por caminho), verificação = `verify` dos itens ∪ do pai, `done_when` = itens, evidência/causa em `risks`. Escopo permitido = só arquivos dos itens (mais restrito que o planejado; extensões continuam via Blind Critic).
  - [x] Worktree detached em `base_sha`; Gate 1 só dos projetos afetados; diff do Critic é naturalmente incremental (mudanças não commitadas sobre o tip). Worktrees de repos fora do plano são removidos após a entrega.
  - [x] Consolidate sempre determinístico: As-Built próprio `.bitrail/specs/<run_id_fu>.md` + linha no INDEX (o vínculo com o pai fica no objetivo da spec sintética; não reescreve o As-Built do pai).
  - [x] Delivery `update_branch`: mesma branch sem sufixo `-<seq>`, `ExpectedBranchTip` aborta antes de commitar se a branch mudou, `push` sem force, PR existente reaproveitado.
  - [ ] Comentário automático no PR (`gh pr comment` / `tea comment`) — adiado.
  - [ ] Pré-entrega: `request_changes` em `AWAITING_DELIVERY_APPROVAL` — adiado (hoje: aprovar a entrega e abrir follow-up, ou `discard` + nova demanda).
  - [x] `guardrails.max_followups_per_chain` (padrão 3) + `execution_budgets` por run.
  - [x] TUI: tecla `f` / paleta "Ajuste Pós-Entrega" em run `DONE` abre modal com relato obrigatório; Resumo mostra "Ajuste #N de: <pai>"; slug `-fuN` identifica a filha na lista (sem agrupamento visual). CLI: `bitrail followup <run_id> "texto" [--attach <arq>]... [--profile fast|standard|strict]`.
  - [x] `bitrail bench report`: coluna `Escape` (runs entregues com follow-up contendo item `bug` / runs entregues), por provedor.
  - [x] ADR-014 (e cabeçalho do ADR-013 multi-forge).
- **Aceite:** [x] testes de FSM: `update_branch` (fase única de triagem, worktree no tip, run pai byte-idêntica, sem worktrees órfãos), `new_branch` pós-merge, branch movida -> aborta sem commit, só `new_scope` -> sem execução, recusas (feedback vazio, `inspect`, não-`DONE`, branch em uso, limite da cadeia sem alocar run, `discard`), remoto bare com push real + divergência remota; `go vet`, `go test -race`, `go build` verdes.

## M24 — Mapa de Impacto e Memória por Área
- **Pacotes:** `internal/preflight`, `internal/config`, `internal/contracts`, `internal/orchestrator`, `internal/tui`, `cmd/bitrail`, `templates/skills/phases/{map-area,consolidate}.md`.
- **Entregas:**
  - [x] `preflight/impact.go` (0 tokens) via `preflight.Request.Impact` (opcional: `bitrail preflight` da CLI não o usa e mantém o SLA de 500 ms). Teto por projeto `guardrails.impact.timeout_ms` (1500; estouro = mapa parcial, nunca falha a run); cache do `git log` por projeto + `HEAD` em `~/.bitrail/cache/impact/` (escrita atômica):
    - **sementes:** caminhos citados (exato, sufixo ou basename com <= 3 candidatos) + identificadores entre crases, camelCase/PascalCase com "corcova" ou snake_case (palavras comuns nunca viram semente); arquivos com hit viram semente se <= 5;
    - **referências:** `git grep -n -I -w -F` (<= 15 por símbolo, <= 60 no total);
    - **co-change:** `git log --no-merges --name-only -n 500`, ignora commits com > 50 arquivos; suporte >= 3 e confiança >= 0.3, top 5 por semente;
    - **hotspots:** mudanças e commits `fix` em 90 dias dos arquivos relevantes;
    - **cobertura:** teste por convenção (`_test.go` no mesmo dir; `*_test`, `*Test`, `.test`, `.spec`, `test_*` por basename).
  - [x] `01-impact.json` + `01-impact.md` (<= 150 linhas) e seção `# MAPA DE IMPACTO` dentro do `01-context.md` (registrada no manifest), então Discovery, Spec e resume recebem o mapa sem mudar prompts.
  - [x] Memória por área: `.bitrail/areas/<area>.md` com frontmatter YAML `paths:` e `## Armadilhas`; carregadas só se os globs casam com sementes/co-change (`guardrails.impact.max_areas_per_run`, 3 por projeto); arquivos malformados viram nota, nunca erro. Budget Guard: `memory_budgets.area_md_max_lines` (120) e áreas compactáveis.
  - [x] `bitrail map [--paths <glob>]... [--hint <texto>] [--force] @proj <área>`: 1 chamada read-only (skill `map-area`, fallback embutido) com arquivos da área + mapa de impacto + versão atual; globs do operador prevalecem; área existente só com `--force`.
  - [x] Critic recebe `# CHECKLIST DE IMPACTO` recalculado em Go sobre os arquivos alterados: parceiros de co-change NÃO alterados + alterados sem teste (sinal, não defeito). Referências a símbolos alterados (parse de diff) ficaram fora.
  - [x] Contrato E: `file` aceita `.bitrail/areas/<area>.md` com `append_landmine`/`upsert_section` (+ `paths` para criar área); schema nativo atualizado. Follow-up `bug` com causa vira armadilha determinística só em área EXISTENTE que case com os arquivos do item.
  - [x] TUI: Resumo mostra "Impacto: N ref · M co-change · áreas: …".
  - [x] ADR-015.
- **Aceite:** [x] repo sintético com co-change e chamador ocultos detectados; cache invalidado ao mudar `HEAD`; timeout gera mapa parcial; prosa sem identificadores não semeia; área não casada nunca entra no contexto; impacto desligado não vaza para prompts; armadilha de follow-up dentro da seção existente; `bitrail map` respeita globs e `--force`; `go vet`, `go test -race`, `go build` verdes.

## Checkpoint (M24 -> M25)
- Rodar >= 3 demandas reais com M24 (incluir 1 projeto ZF1 e 1 Flutter legado) e comparar no `bitrail bench report` (`First-Pass`, `Escape Rate`, `Fresh Tokens/Accepted Run`) antes de iniciar M25.

## M25 — Perfil Legado (`maturity: legacy`)
- **Pacotes:** `internal/config`, `internal/contracts`, `internal/orchestrator`, `internal/tui`, `templates/skills/phases/{discovery,spec,critic,execute}.md`.
- **Entregas:**
  - [x] `projects.yaml: maturity: modern|legacy` (padrão `modern`); `ResolveEffectivePolicy` aplica a política legado se qualquer projeto da demanda for `legacy`, sem rebaixamento por prompt ou intent.
  - [x] Contrato B v2 (retrocompatível): `impact_map {entry_points, callers, data_writes, side_effects, contracts_touched, unknowns}` e `assumptions[] {id, text, confidence: high|medium|low, evidence}` (string antiga aceita). Go: premissa `low` sem pergunta correspondente força `needs_clarification`.
  - [x] Confirmação de premissas em lote na aba Perguntas (`space` alterna); premissa rejeitada vai para a Spec como "premissa falsa"; não conta no teto de perguntas.
  - [x] Rodadas: `guardrails.max_discovery_rounds` (padrão 2, máx. 2), <= 5 perguntas por rodada; a 2ª rodada recebe só as respostas e os `unknowns` restantes.
  - [x] Testes de caracterização: Spec ganha `characterization[] {project, test_path, covers[], expected_behavior_change[]}`, obrigatório quando arquivo alterado não tem teste (`01-impact.json`). Executor escreve os testes primeiro; Gate 1 os roda em worktree temporário em `base_sha` (só os arquivos de teste copiados) e no resultado: ambos devem passar, exceto os declarados em `expected_behavior_change`. Registro em `06-gate1.json.characterization`.
  - [x] Critic legado: checklist de chamadores/co-change; chamador impactado não tratado nem justificado = `major`.
  - [x] Fatias: Go devolve a Spec com feedback determinístico ("dividir em etapas") se exceder `legacy.max_plan_files` (padrão 8) ou `legacy.max_areas` (padrão 2), salvo aprovação humana explícita do excedente.
  - [x] `done_when` verificável (todos os perfis): item `{criterion, verify}` com comando executado pelo Gate 1; string antiga = critério manual, entregue ao Critic como checklist.
  - [x] ADR-017 (Política legado resolvida em Go).
- **Aceite:** [x] fixture legado sintético prova chamador oculto no mapa de impacto, no checklist do Critic e reprovação quando ignorado; teste de caracterização falhando em `base_sha` reprova o Gate 1; política legado não rebaixável; (dogfooding em campo pendente do operador: 1 demanda real em ZF1 e 1 em Flutter legado).

## M26 — Hardening de Qualidade dos Agentes
- **Entregas:**
  - [ ] Checkpoint por pass: `refs/bitrail/<run_id>/pass-<n>` no worktree antes de cada EXECUTE; se o Gate 1 do FIX_PASS piorar (mais checks falhando), restaura o pass anterior antes de escalar.
  - [ ] Evidência dos achados do Critic: Go rebaixa para `minor` um `blocker`/`major` cujo `file` não está no diff nem no checklist de impacto (registrado em `07-review.json.downgraded`).
  - [ ] Evals por fase em `evals/phases/` (fixtures + validação determinística dos contratos), seguindo o padrão de `evals/intent/`; obrigatórios ao alterar `templates/skills/phases/*`.

## DONE WHEN (MVP v0.1)
- [x] `go vet ./...` e `go test -race ./...` retornam exit code 0 em todos os pacotes.
- [x] Nenhuma chamada de agente entra em loop aberto (`max_fix_passes: 1` respeitado e testado).
- [x] Uma demanda real multi-repo atravessa ponta a ponta pela TUI: `Nova Demanda (@proj) -> Pre-flight -> Discovery -> Perguntas -> Spec -> Worktree Execute -> Gate 1 + Blind Critic -> As-Built & .bitrail/ -> Branch + Commits + PR`.
