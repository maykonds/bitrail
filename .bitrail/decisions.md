# BitRail — Decisões Arquiteturais (ADRs)

## ADR-001: Go + Bubble Tea
- **Status:** Aceito (`bootstrap-M0`)
- **Decisão:** Implementar o BitRail como binário único em Go (`Go 1.22+`) com TUI em Bubble Tea (Elm architecture).
- **Motivo:** Concorrência nativa por canais, controle fino de subprocessos e eliminação de condições de corrida presentes em TUIs imperativas (`gocui`) durante streaming de `stdout` e formulários dinâmicos.

## ADR-002: Headless `-p` + Handoff em Disco
- **Status:** Aceito (`bootstrap-M0`)
- **Decisão:** Tratar CLIs locais (`claude`, `agy`, `codex`) como *workers* descartáveis invocados via `-p`, com handoff exclusivo por artefatos versionados em `~/.bitrail/runs/`.
- **Motivo:** Garante retomada após falhas, auditoria completa e troca transparente de modelos entre fases sem depender de estado conversacional opaco.

## ADR-003: Dual-Model Routing + Blind Critic
- **Status:** Aceito (`bootstrap-M0`)
- **Decisão:** Usar modelo forte (`orchestrator`) para Discovery, Spec, Critic, Consolidate e Init-Repo, e modelo rápido (`executor`) para Execute. O Blind Critic recebe apenas `05-spec.md`, `git diff` e `06-gate1.json`.
- **Motivo:** Concentra raciocínio arquitetural onde importa, reduz custo/latência na edição e elimina viés de confirmação na revisão.

## ADR-004: Anti-Loop / Circuit Breaker
- **Status:** Aceito (`bootstrap-M0`)
- **Decisão:** Proibir loops autônomos controlados pelo agente (`/goal`) e impor `max_fix_passes: 1` na FSM, escalando falhas persistentes para `ESCALATED` na TUI.
- **Motivo:** Protege custo de tokens, tempo de execução e qualidade contra ciclos improdutivos.

## ADR-005: Memória Viva com Divulgação Progressiva
- **Status:** Aceito (`bootstrap-M0`)
- **Decisão:** O pre-flight carrega `.bitrail/{context,rules,decisions}.md` e `.bitrail/specs/INDEX.md`, nunca o corpo de specs antigas. Atualizações passam por Budget Guard determinístico de linhas (`max_compaction_passes: 1`).
- **Motivo:** Preserva contexto arquitetural de longo prazo sem sofrer *context bloat*.

## ADR-006: Delivery Git/PR Determinístico (0 tokens)
- **Status:** Aceito (`bootstrap-M0`)
- **Decisão:** Criar branch, dividir commits (`código` + `docs(bitrail)`), executar `git push` e abrir PR via `gh` usando `text/template` Go exclusivamente em `internal/gitops`.
- **Motivo:** Elimina gasto de tokens e risco de comandos Git incorretos na fase de entrega.

## ADR-007: Schemas JSON Inline nos Prompts de Fase
- **Status:** Aceito (`M5-v0.1.0`)
- **Decisão:** Embutir o schema JSON exato dos Contratos B–E em `templates/skills/phases/*.md` e injetar `run_id`/`pass` explicitamente nos prompt builders de `internal/orchestrator/fsm.go`.
- **Motivo:** Calibração de dogfooding: agentes `-p` *single-shot* sem histórico não precisam adivinhar nomes de campos nem gastar retries de reparo JSON.

## ADR-008: Reparo Determinístico de JSON antes do LLM
- **Status:** Aceito (`M6`)
- **Decisão:** `contracts.ParseJSON` aplica reparos determinísticos (START sem END, cercas ```json, vírgula final, aspas tipográficas fora de strings) antes de qualquer retry LLM; o repair LLM recebe o trecho a partir do último `START` (ou a cauda da saída) e o schema extraído do primeiro bloco ```json da skill de fase (`ComposedSkills.PhaseSchemaHint`), que continua sendo a fonte única do schema.
- **Motivo:** Falhas mecânicas não consomem tokens e os ≤ 2 retries deixam de ser desperdiçados com o trecho errado da saída.

## ADR-009: Diff com Orçamento para Fases LLM
- **Status:** Aceito (`M7`)
- **Decisão:** Critic e Consolidate recebem `gitops.DiffWithOptions` com `guardrails.diff_budget` (16 KB/arquivo, 120 KB total) e `diff_exclude_globs` (lockfiles/gerados viram linha `[omitted: …, +A -D]`), sempre precedido do `git diff --stat` completo. O diff é coletado uma vez por pass e reutilizado no Consolidate. O Diff Scope Guard continua usando `ChangedFiles` (lista completa), nunca o diff truncado.
- **Motivo:** Lockfiles e código gerado dominavam o contexto do Critic sem valor de revisão.

## ADR-010: Telemetria de Custo por Fase
- **Status:** Aceito (`M7`)
- **Decisão:** `agents.Result.Usage` é extraído apenas de campos reportados pelo CLI (claude `result`: `usage.*`, `total_cost_usd`, `num_turns`; codex `turn.completed.usage`); formatos não observados (agy) ficam zero, nunca estimados. `meta.json` acumula `usage` por fase (`omitempty`), com retries de reparo em `repair`.
- **Motivo:** Medir antes de otimizar tokens, sem inventar números.

## ADR-011: Backpressure por Coalescência de Stream e Render por Frame
- **Status:** Aceito (`M8`)
- **Decisão:** O orchestrator agrupa deltas de texto `EventAgentStream` do mesmo fase/projeto (≤ 50 ms ou 4 KB) sob um único mutex de envio; qualquer outro evento força o flush antes, então nada é descartado nem reordenado. Na TUI, append de log só atualiza caches incrementais e o `viewport.SetContent` acontece uma vez por `View()`; artefatos vêm de cache por `runID` + `mtime`/tamanho carregado via `tea.Cmd`, e eventos de estado atualizam a `RunMeta` em memória (sem `ListRuns`).
- **Motivo:** Agentes verbosos geravam um evento e um re-render completo por token, bloqueando a FSM e deixando a TUI quadrática.

## ADR-012: Demandas Simultâneas com Travas por Recurso
- **Status:** Aceito (`M10`)
- **Decisão:** A TUI mantém um `runSlot` por run ativa (fase, logs ao vivo, checkpoint, cancelamento) até `guardrails.max_concurrent_runs`; acima disso a demanda entra em fila FIFO e inicia quando uma vaga abre. Checkpoints e escaladas de runs em segundo plano viram badge na lista + status (nunca roubam a seleção); decisões vão sempre para a run selecionada. Um `orchestrator.KeyedLocks` por processo serializa o git do repositório original (`repo:<dir>`: worktree add/remove, entrega com branch única `-<seq>` se já existir) e os checks do Gate 1 por projeto (`checks:<projeto>`). Cada run recebe snapshot (`Clone`) de `config`/`projects`; o run id é reservado com `os.Mkdir` exclusivo.
- **Motivo:** Conduzir várias demandas em paralelo sem corromper refs git, sem colisão de recursos fixos (containers docker, portas) entre worktrees do mesmo projeto e sem corrida de dados com edições na TUI. O Executor ainda pode rodar comandos próprios em paralelo: o prompt avisa quando outra run usa o mesmo projeto.

## ADR-013: PR Provider por Projeto (gh/tea/auto)
- **Status:** Aceito (`2026-11-30_02-tem-projetos-que-usam-o-github-por-m-h-p`)
- **Decisão:** Estender ADR-006 com `projects.yaml: pr_provider` (`auto|gh|tea|none`, sobrescrevendo `delivery.pr_provider`), `delivery.gitea_hosts` e `delivery.{gh,tea}_binary`. O modo `auto` resolve determinística e localmente via `git remote get-url origin` (`github.com` -> `gh`, host em `gitea_hosts` -> `tea`, caso contrário erro). Em `commit_push_pr`, provider e CLI (`exec.LookPath`) são verificados em todos os projetos antes do primeiro commit; PRs Gitea usam `tea pr create` reutilizando o login do usuário e prefixo `WIP: ` quando `pr_draft: true`.
- **Motivo:** Suportar repositórios GitHub e Gitea na mesma workspace mantendo 0 tokens, sem gerenciar tokens/API no BitRail e sem falhas parciais após commits/pushes.

## ADR-014: Follow-up Pós-Entrega como Run Filha Imutável
- **Status:** Aceito (`M23`)
- **Decisão:** Ajustes após a entrega são runs novas (`meta.kind: followup`, `parent_run_id`, `chain_root_id`, `followup_seq`); a run pai `DONE` nunca é reaberta. `ResolveFollowupBase` (Go, 0 tokens) decide por repo: `update_branch` (worktree no tip da branch entregue, commits na mesma branch, push sem force, PR existente atualiza; `ExpectedBranchTip` aborta antes de commitar se a branch mudou) ou `new_branch` (branch já mergeada → parte da default). A fase `TRIAGE` (1 chamada read-only sobre o código entregue) gera o Contrato G `05-delta-spec.json`; itens `new_scope` nunca executam; os itens `bug|adjust` viram em Go uma `05-spec.json` sintética que reutiliza Execute, Gate 1, Blind Critic e Delivery sem fork. Consolidate é sempre determinístico. `guardrails.max_followups_per_chain` (padrão 3) limita a cadeia.
- **Motivo:** Fechar o ciclo "testei e algo falhou" sem refazer Discovery/Spec nem reavaliar a entrega inteira, mantendo auditoria imutável (ADR-002) e zero loops autônomos (ADR-004: cada follow-up é iniciado por humano).

## ADR-015: Mapa de Impacto Determinístico + Memória por Área
- **Status:** Aceito (`M24`)
- **Decisão:** O preflight das runs calcula em Go (git grep/log, 0 tokens, cache por `HEAD`, teto de tempo com resultado parcial) sementes, referências, co-change, hotspots e cobertura, embutidos em `01-context.md` e persistidos em `01-impact.{json,md}`. Conhecimento de áreas fica em `.bitrail/areas/<area>.md` (frontmatter `paths:` + `## Armadilhas`), carregado só quando os globs casam com o impacto (máx. 3 por projeto, 120 linhas cada) — estende ADR-005. O Blind Critic continua cego ao Executor, mas recebe um checklist de co-change dos arquivos alterados (estende ADR-003). `bitrail map` documenta áreas sob demanda; armadilhas entram via `append_landmine` (Consolidate LLM ou follow-up `bug`, nunca criando área sem globs).
- **Motivo:** Em legado o risco está no acoplamento escondido no código; perguntas ao humano e uma memória global de 200 linhas não o capturam. Sinais históricos baratos e memória por região dão evidência sem inflar o contexto de demandas que não tocam a área.


## ADR-016: Comandos de Leitura Pré-aprovados para Agentes que Buscam via Shell
- **Status:** Aceito (pós-`M24`, validado em run real com agy)
- **Decisão:** Em toda chamada `read_only` sem `AllowedCommands` próprios, CLIs com `SingleCommandShell` (agy) recebem `agents.ReadOnlyCommands` como allow-rules e uma instrução de um comando por chamada no prompt; claude (ferramentas nativas no modo plan) não muda. Skills ausentes de `phases/`/`intent/` caem nos templates embutidos e `bitrail init --upgrade` atualiza as alteradas (com `.bak`).
- **Motivo:** Em headless o agy nega comandos fora da allow-list e também comandos encadeados (`|`, `;`, `&&`) mesmo com cada segmento liberado; a Discovery terminava com saída vazia. `find`/`sed`/`awk`/`xargs` ficam de fora por poderem escrever/executar.

## ADR-017: Política Legado Determinística Resolvida em Go
- **Status:** Aceito (`M25`)
- **Decisão:** Declarar `projects.yaml: maturity: modern|legacy` (padrão `modern`) e resolver a política legado determinísticamente em Go (`ResolveEffectivePolicy`) sempre que qualquer `@projeto` da demanda for `legacy`, bloqueando rebaixamento para `fast` por CLI, prompt ou `IntentIR`. Em modo legado: (1) Contrato B v2 exige `impact_map` e `assumptions[]` com confiança (`low` sem pergunta correspondente força `needs_clarification`), com confirmação em lote na TUI e até `max_discovery_rounds: 2` (2ª rodada recebe apenas respostas + `unknowns`); (2) arquivos modificados sem teste em `01-impact.json` exigem `characterization[]` na Spec, executado pelo Gate 1 em worktree temporário em `base_sha` (apenas `test_path` copiado) e no resultado, devendo ambos passar salvo `expected_behavior_change`; (3) Specs que excedam `legacy.max_plan_files` (8) ou `legacy.max_areas` (2) sofrem 1 devolução determinística (`"dividir em etapas"`) e só avançam acima do teto com `AllowOversize` explícito; (4) o Blind Critic recebe chamadores externos não alterados extraídos via `git diff` + `git grep` e reprova (`major`) chamadores impactados ignorados. Em todos os perfis, `done_when` aceita `{criterion, verify}` (executado no Gate 1) além de string manual (checklist do Critic).
- **Motivo:** Repositórios legados (ex.: ZF1, Flutter legado) têm alto acoplamento oculto e baixa cobertura de testes; deixar o rigor depender de disciplina de prompt ou recomendação do modelo permite regressões silenciosas. Impor as travas em Go preserva 0 loops abertos (ADR-004) e cegueira do Critic ao Executor (ADR-003).

## ADR-018: Rebrand para BitRail, Repository Authority e Adoção Zero-Config (Ondas 0–2)
- **Status:** Aceito (pós-`M25`)
- **Decisão:** (1) Renomear módulo, binário, home e memória de `koda`/`.koda/` para `bitrail`/`.bitrail/` (*Blueprint · Implement · Test on Rails*, corte limpo antes do rollout); (2) Adotar *Repository Authority* via `.bitrail/project.yaml` versionável no repo (`auto < .bitrail/project.yaml < ~/.bitrail/projects.yaml`), incluindo `characterization_policy: required|best_effort|manual` para repos C/hardware; (3) Adicionar Zero-Config no `cwd` + auto-detecção de CLI no `bitrail init` + modo `--plan-only`/`--out-spec`; (4) Enriquecer PR com `DoneWhen`, `EdgeCases`, `QAScenarios` e `Risks`, exigindo `len(done_when) >= 1` em `schema_version >= 2`; (5) Conter bloat de contexto rotacionando `.bitrail/specs/INDEX.md` (>50 entradas → `ARCHIVE.md`, 0 tokens), pulando Spec As-Built em `FAST` não promovido e definindo default `consolidate_mode: auto`; (6) Isolar drivers CLI (`driver_{claude,agy,codex}.go`), impor paridade bidirecional struct/JSON Schema/templates + `evals/phases/`, e calibrar `strict` (exige `impact_map` e `edge_cases`) + `--allow-legacy-fast` (teto de 2 arquivos).
- **Motivo:** Eliminar colisão de nome no ecossistema, reduzir fricção de setup para a equipe multidisciplinar (Mobile/Flutter, Backend, QA, C/Hardware), entregar valor imediato na fronteira do PR e reduzir o *Wrapper Tax* de manutenção das CLIs.
