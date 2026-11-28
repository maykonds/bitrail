# KODA — Knowledge-Oriented Dev Agent (Master Bootstrap & Spec v0.1)

> **Instrução direta para o Agente CLI Local:** este documento é a fonte única de verdade para iniciar e implementar o projeto **KODA**.
> 1. **Bootstrap (M0):** caso o repositório ainda esteja vazio, materialize primeiro a estrutura orientada a agentes do próprio KODA (`AGENTS.md`, `CLAUDE.md`, `.koda/context.md`, `.koda/rules.md`, `.koda/decisions.md`, `.koda/specs/INDEX.md`) e os templates em `templates/` a partir das seções deste arquivo.
> 2. **Execução incremental:** implemente **estritamente 1 milestone por sessão** (`M1 -> M2 -> M3 -> M4 -> M5`). Nunca acople a TUI Bubble Tea antes da FSM headless (`M1`–`M3`) estar verde.
> 3. **Validação obrigatória por milestone:** rode `go vet ./...` e `go test -race ./...` antes de encerrar cada etapa.

---

## 1. Visão Geral e Spec Mestre (MVP v0.1)

### OBJECTIVE & NON-GOALS
- **Objetivo:** construir o **KODA**, uma TUI orquestradora em Go (**Bubble Tea**, com navegação e ergonomia estilo `lazygit`/`lazydocker`) que coordena agentes CLI locais (`claude`, `agy`, `codex`) em modo *headless* (`-p`), seguindo um fluxo **spec-driven**, eficiente em tokens, com verificação por **Blind Critic**, memória arquitetural viva (`.koda/`) nos repositórios-alvo e entrega determinística de branch, commits e Pull Request.
- **Fora de escopo na v0.1 (Non-Goals):**
  - Reimplementar SDK de LLM, autenticação de provedor, parser de diff próprio ou servidor MCP (o KODA orquestra os CLIs locais instalados).
  - Execução de agentes em loops autônomos abertos (estilo `/goal`).
  - Execução paralela de múltiplas demandas simultâneas.
  - Roteamento híbrido entre provedores distintos na mesma demanda (ex.: Orquestrador `claude` + Executor `agy` fica para v0.3+).
  - Suporte nativo a Windows (foco inicial Linux x64).

### PRIORITIES (ordem estrita de desempate em caso de conflito)
1. **Eficiência de tokens e determinismo ("usar menos para fazer mais"):** pre-flight local em Go, chamadas `-p` *single-shot*, zero loops autônomos e entrega Git/PR com 0 tokens.
2. **Segurança e isolamento:** segregação rígida de permissões por fase (`read-only` antes da execução), `git worktree` isolado por `@projeto`, Diff Scope Guard e aprovação humana explícita.
3. **Confiabilidade e auditabilidade:** máquina de estados determinística (FSM) em Go, handoff por artefatos versionados em disco (`~/.koda/runs/`), gravação atômica e contratos JSON validados.
4. **Ergonomia TUI:** interface responsiva, 100% operável por teclado, direta e previsível no padrão `lazygit`/`lazydocker`.

### CONSTRAINTS (invariantes invioláveis)
- **Zero loops autônomos abertos:** proibido usar `/goal` ou laços abertos controlados pelo LLM. Em caso de falha no Gate 1 ou Gate 2, o motor permite no máximo **`max_fix_passes: 1`** (um único passe cirúrgico recebendo apenas os erros concretos). Se a falha persistir, a FSM transita obrigatoriamente para `ESCALATED` e devolve o controle na TUI.
- **Desacoplamento total Motor ↔ TUI:** `internal/orchestrator` nunca importa `bubbletea` ou `lipgloss`; toda comunicação ocorre por canais tipados de eventos (`<-chan Event`) e métodos de comando/decisão humana.
- **Zero processos órfãos:** todo subprocesso de CLI local deve rodar com `SysProcAttr{Setpgid: true}` e ser encerrado via kill do process group (`-pgid`) em cancelamento (`Ctrl+C`) ou timeout de fase.
- **Permissões estritas por fase:** `Discovery`, `Spec`, `Critic` e `Init-Repo` rodam sempre em modo `read-only`. Escrita em disco só ocorre na fase `Execute` (código no worktree) e `Consolidate` (arquivos `.koda/` no worktree).
- **Persistência atômica:** toda escrita em `~/.koda/` usa arquivo temporário + `os.Rename`.
- **Entrega Git/PR 100% determinística (0 tokens):** criação de branch, commits, `git push`, corpo de PR (via `text/template` Go) e `gh pr create` são executados exclusivamente pelo pacote `internal/gitops`.
- **Anti-bloat de memória:** atualizações em `.koda/` passam por **Budget Guard** determinístico de linhas (`AGENTS.md <= 80`, `context.md <= 200`, `rules.md <= 150`, `decisions.md <= 200`), permitindo no máximo `max_compaction_passes: 1`.

### TARGET
- **Plataforma:** Linux x64, binário Go único (`Go 1.22+`), sem dependências de runtime externas além de `git`, `gh` (opcional para PR) e os CLIs locais configurados.
- **CLIs locais suportados (com par Orquestrador / Executor):**
  - `claude`: Orquestrador `opus` | Executor `sonnet`
  - `agy`: Orquestrador `neon` | Executor `hydrogen`
  - `codex`: Orquestrador `gpt-astra` | Executor `sol`
- **Orçamentos de desempenho:** `preflight` determinístico < 500 ms (0 chamadas LLM); UI Bubble Tea sem travamentos durante streaming de `stdout`.

---

## 2. Arquitetura e Estrutura de Diretórios

### 2.1 Repositório do binário Go (`koda/`)
```text
koda/
├── AGENTS.md                       # Entrada curta (<= 80 linhas) para qualquer agente CLI
├── CLAUDE.md                       # Ponteiro fino (@AGENTS.md)
├── MILESTONES.md                   # Checklist executável M0–M5
├── go.mod
├── .koda/                          # Memória viva do próprio KODA
│   ├── context.md
│   ├── rules.md
│   ├── decisions.md
│   └── specs/
│       └── INDEX.md
├── cmd/koda/
│   └── main.go                     # Subcomandos: (default TUI), init, preflight, run, init-repo
├── internal/
│   ├── config/                     # Load/validate/save de config.yaml e projects.yaml
│   ├── contracts/                  # Structs Go dos Contratos A–F + extrator/validador JSON
│   ├── skills/                     # Compositor de 4 camadas (Global -> Stack -> Project -> Phase)
│   ├── preflight/                  # Parser @projeto + coleta determinística -> 01-context.md
│   ├── store/                      # Gestão de runs/, escrita atômica e histórico
│   ├── agents/                     # Interface AgentRunner + adapters (claude, agy, codex) + streaming
│   ├── gitops/                     # Worktrees, diff, Scope Guard, branches, commits, push, gh pr
│   ├── orchestrator/               # FSM determinística (Fases 1–8), circuit breakers, Budget Guard
│   └── tui/
│       ├── app.go                  # Root model Bubble Tea, layout 30/70, foco e roteamento
│       ├── keymap.go               # Atalhos estilo lazygit
│       ├── panes/                  # demands.go, projects.go, agents.go, detail.go
│       └── modals/                 # composer.go (@ autocomplete), questions.go, config_edit.go
└── templates/                      # Embeddados via //go:embed para `koda init`
    ├── config.yaml
    ├── projects.yaml
    ├── repo-koda/PR_TEMPLATE.md
    └── skills/
        ├── global/base.md
        └── phases/{discovery,spec,execute,critic,consolidate,init-repo}.md
```

### 2.2 Workspace local do usuário (`~/.koda/`)
```text
~/.koda/
├── config.yaml                     # Agentes, modelos (Orq/Exec), guardrails, budgets e delivery
├── projects.yaml                   # Registro de projetos para resolução de @projeto
├── skills/                         # Skills customizáveis pelo usuário (global, stacks, projects, phases)
├── worktrees/                      # Worktrees isolados temporários por <run_id>/<project>
└── runs/
    └── YYYY-MM-DD_NN-<slug>/
        ├── meta.json               # Estado FSM, agente/modelos, @projetos, timestamps
        ├── 01-context.md           # Pre-flight determinístico + skills compiladas
        ├── 02-discovery.md         # Mapeamento técnico legível
        ├── 03-questions.json       # Dúvidas estruturadas (Contrato B)
        ├── 04-answers.json         # Respostas humanas da TUI (Contrato B)
        ├── 05-spec.json            # Spec estruturada executável (Contrato C)
        ├── 05-spec.md              # Spec canônica legível (renderizada pelo Go)
        ├── 06-execution.log        # Stream de saída do Executor
        ├── 06-gate1.json           # Checks determinísticos + Diff Scope Guard (Contrato D)
        ├── 07-review.json          # Veredicto do Blind Critic (Contrato D)
        ├── 08-consolidation.json   # Spec As-Built e updates de .koda/ (Contrato E)
        └── 09-delivery.json        # Branches, commits, push e URLs de PR (Contrato F)
```

### 2.3 Arquitetura Orientada a Agentes nos repositórios-alvo (`<repo>/`)
```text
<raiz-do-projeto>/
├── AGENTS.md                       # Índice curto (<= 80 linhas): comandos e ponteiros para .koda/
├── CLAUDE.md                       # Ponteiro fino opcional (@AGENTS.md)
└── .koda/
    ├── context.md                  # Módulos, entrypoints, arquitetura e fronteiras (<= 200 linhas)
    ├── rules.md                    # Invariantes, padrões e armadilhas do legado (<= 150 linhas)
    ├── decisions.md                # ADRs concisos com run_id e supersedes (<= 200 linhas)
    └── specs/
        ├── INDEX.md                # Índice de 1 linha por Spec As-Built (divulgação progressiva)
        └── <run_id>.md             # Spec final reconciliada pós-execução
```

---

## 3. Decisões Arquiteturais (ADRs)

- **ADR-001 (Go + Bubble Tea):** Go entrega binário único, concorrência nativa por canais e controle fino de subprocessos; Bubble Tea (Elm architecture) evita condições de corrida presentes em TUIs imperativas (`gocui`) durante streaming de `stdout` e formulários dinâmicos.
- **ADR-002 (Headless `-p` + Handoff em Disco):** tratar CLIs locais como *workers* descartáveis com artefatos explícitos em `~/.koda/runs/` garante retomada após falhas, auditoria completa e troca transparente de modelos entre fases.
- **ADR-003 (Dual-Model Routing + Blind Critic):** o modelo forte (`orchestrator`) concentra raciocínio arquitetural (Discovery, Spec, Critic, Consolidate) e o modelo rápido (`executor`) executa edições cirúrgicas guiadas pela Spec. O Blind Critic recebe apenas `05-spec.md`, `git diff` e `06-gate1.json`, eliminando viés de confirmação.
- **ADR-004 (Anti-Loop / Circuit Breaker):** proibido delegar controle de loop ao agente (`/goal`). Limite rígido de `max_fix_passes: 1` protege custo, tempo e qualidade, escalando casos complexos ao humano na TUI.
- **ADR-005 (Memória Viva com Divulgação Progressiva):** o pre-flight carrega `.koda/{context,rules,decisions}.md` e `.koda/specs/INDEX.md`, mas nunca o corpo de specs antigas. O Budget Guard impede degradação por *context bloat*.
- **ADR-006 (Delivery Git/PR Determinístico):** criar branch, dividir commits (`código` + `docs(koda)`), fazer push e abrir PR via `gh` usando template Go elimina custo de tokens e risco de comandos git errados.

---

## 4. Máquina de Estados Determinística (Fases 1 a 8)

```text
[1. PREFLIGHT (Go, 0 tokens)]
        │ 01-context.md
        ▼
[2. DISCOVERY (Orquestrador, Read-Only)]
        │ 02-discovery.md + 03-questions.json
        ├──(status == ready_for_spec)───────────────────────┐
        ▼ (needs_clarification)                             │
[3. AWAITING_ANSWERS (Humano na TUI)]                       │
        │ 04-answers.json                                   │
        ▼                                                   ▼
[4. SPEC (Orquestrador, Read-Only)] ◄───────────────────────┘
        │ 05-spec.json + 05-spec.md
        ▼
[4B. AWAITING_SPEC_APPROVAL (Humano na TUI)]
        ├──(rejeitado com feedback)──► volta para [3] ou [4]
        ▼ (aprovado)
[5. EXECUTE (Executor, Git Worktree por @projeto, ordem = execution_order)]
        │ edições + 06-execution.log
        ▼
[6A. GATE 1 — Determinístico (Go: checks do projects.yaml + Diff Scope Guard)]
        │ 06-gate1.json
        ▼
[6B. GATE 2 — Blind Critic (Orquestrador, Read-Only, isolado)]
        │ 07-review.json
        ├──(falha Gate 1 ou Gate 2)
        │     ├──(fix_passes < max_fix_passes [1])──► [5. FIX_PASS cirúrgico]
        │     └──(fix_passes >= 1)──────────────────► [ESCALATED -> TUI]
        ▼ (Gate 1 OK && Critic approve)
[7. CONSOLIDATE (Orquestrador: Spec As-Built + updates .koda/)]
        │ 08-consolidation.json -> Budget Guard Go (máx. 1 compactação)
        ▼
[8A. AWAITING_DELIVERY_APPROVAL (Humano na TUI: aba Diff & PR)]
        ├──(descartar)──► limpa worktrees -> [CANCELLED]
        ▼ (aprovar entrega)
[8B. DELIVERY (Go, 0 tokens: branch, commits, push, gh pr create, limpa worktrees)]
        │ 09-delivery.json
        ▼
[DONE]
```

**Fluxo auxiliar (`koda init-repo <project>` / atalho `i` na TUI):**
1. Executa pre-flight básico do repositório existente.
2. Invoca `Orquestrador` em modo `read-only` com `skills/phases/init-repo.md`.
3. Apresenta preview de `AGENTS.md` e `.koda/*` para confirmação humana e grava os arquivos respeitando os limites de linha.

---

## 5. Layout e Navegação TUI (Bubble Tea — Estilo `lazygit` / `lazydocker`)

### Estrutura Visual (Grid 30% / 70% + Barra Inferior Fixa)
- **Coluna Esquerda (30%, 3 painéis empilhados com borda destacada no painel ativo):**
  - **`[1] Demandas`:** histórico de `runs/` ordenado por atualização recente, com badges (`[PRE]`, `[DISC]`, `[WAIT]`, `[SPEC]`, `[EXEC]`, `[CRIT]`, `[CONS]`, `[REV]`, `[ESC]`, `[DONE]`, `[ERR]`) e tags `@projeto`.
  - **`[2] Projetos (@)`:** projetos de `projects.yaml` (ID `@nome`, stack, branch atual, indicador se possui `.koda/`). Atalhos: `a` adicionar, `e` editar, `i` executar `init-repo`.
  - **`[3] Agentes & Modelos`:** lista `claude`, `agy`, `codex` com indicador de binário encontrado no `PATH`, checkbox habilitado (`Space`), marcador ativo (`Enter`) e par exibido (`Orq: opus | Exec: sonnet`; `e` para editar modelos).
- **Coluna Direita (70%, contextual ao painel focado):**
  - Com `[1] Demandas` focado, exibe abas alternáveis por `[` e `]`:
    1. `Resumo`: fase atual, modelo usado, `@projetos`, tempo e status dos Gates.
    2. `Perguntas`: formulário interativo para `03-questions.json` com opções selecionáveis, pré-seleção do `default`, nota livre e envio para `04-answers.json`.
    3. `Spec`: `05-spec.md` renderizado com **Glamour** + ações `[Enter]` Aprovar para Execução / `[r]` Rejeitar com feedback.
    4. `Logs -p`: `viewport` com streaming em tempo real e autoscroll.
    5. `Diff & PR`: diff consolidado dividido em **Código** vs. **Spec As-Built & Memória `.koda/`**, toggles (`split_memory_commit`, incluir/pular `.koda/`, estratégia `commit_push_pr | commit_push | commit_only`), edição opcional de branch/título e confirmação de entrega.
  - Com `[2] Projetos` focado: detalhes do `projects.yaml`, status git e preview de `.koda/`.
  - Com `[3] Agentes` focado: flags configuradas, modelos Orquestrador/Executor e status de health check.
- **Modal `[n] Nova Demanda` (global):**
  - `textarea` centralizado via `lipgloss.Place`.
  - **Autocomplete `@projeto` ao vivo:** a cada `tea.KeyMsg`, avalia regex `(?:^|\s)@([a-zA-Z0-9_-]*)$` antes do cursor, filtra `projects.yaml` e exibe popup flutuante; `Tab`/`Enter` completa `@id ` e fixa o chip do projeto no cabeçalho da demanda.
  - Exibe agente/modelos ativos com opção rápida de override apenas para aquela run e `Ctrl+S` para disparar.

### Keybindings Principais
| Tecla | Escopo | Ação |
| :--- | :--- | :--- |
| `1`, `2`, `3` | Global | Foca Demandas, Projetos ou Agentes |
| `h`/`l` ou `Tab` | Global | Alterna foco entre coluna esquerda e painel direito |
| `j`/`k` ou setas | Lista / Viewport | Navega itens ou rola conteúdo |
| `[` / `]` | Painel direito | Alterna abas (`Resumo`, `Perguntas`, `Spec`, `Logs -p`, `Diff & PR`) |
| `n` | Global | Abre modal de Nova Demanda com autocomplete `@projeto` |
| `Space` | Agentes / Perguntas / Diff | Toggle habilitado / marca opção / toggle commit `.koda/` |
| `Enter` | Contextual | Ativa agente, confirma resposta, aprova Spec ou dispara Delivery |
| `a` / `e` / `d` | Projetos / Agentes / Demandas | Adicionar, editar ou arquivar/descartar |
| `i` | Painel `[2] Projetos` | Executa `init-repo` (bootstrap de `.koda/`) |
| `Ctrl+C` | Execução / Global | Mata process group do subprocesso ativo com segurança (ou sai se ocioso) |
| `q` | Global (fora de inputs) | Encerra TUI |

---

## 6. Contratos de Dados (A–F) e Regras de Parsing

### Delimitação e Reparo de JSON
Toda chamada `-p` que retorna dados estruturados deve envolver o JSON em:
```text
<<<KODA_JSON_START>>>
{ ... }
<<<KODA_JSON_END>>>
```
1. Extrair conteúdo entre `<<<KODA_JSON_START>>>` e `<<<KODA_JSON_END>>>` (fallback: último bloco cercado por JSON válido).
2. Validar unmarshal e regras de domínio em Go.
3. Em erro, acionar retry de reparo enviando **apenas** o trecho malformado + erro do parser Go (máx. `max_json_repair_retries: 2`).

### Contrato A — `01-context.md` (Pre-flight Go, 0 tokens)
Seções fixas:
1. `# DEMANDA` (`run_id`, timestamp, prompt, `@projetos` resolvidos).
2. `# REGRAS GLOBAIS E DE STACK` (`skills/global/base.md` + `skills/stacks/<stack>.md`).
3. `# CONTEXTO POR PROJETO`: por `@projeto` -> `path`, `stack`, `branch`, `git status --short`, conteúdo de `.koda/{context,rules,decisions}.md` e `.koda/specs/INDEX.md` (se existirem), skills do projeto, `key_files` (truncados por teto de bytes), árvore enxuta (profundidade máx. 4 respeitando `ignore_globs`) e comandos `checks`.

### Contrato B — `03-questions.json` e `04-answers.json`
```json
// 03-questions.json (validação Go: len(questions) <= 5; se status=="ready_for_spec", len==0)
{
  "schema_version": 1,
  "run_id": "2026-11-28_01-ajuste-webhook",
  "status": "needs_clarification | ready_for_spec",
  "affected_projects": ["project-id"],
  "discovered_files": [
    { "project": "project-id", "path": "relative/path", "role": "responsabilidade" }
  ],
  "referenced_past_specs": ["2026-11-20_02-exemplo.md"],
  "assumptions": ["string"],
  "questions": [
    {
      "id": "q1",
      "project": "project-id",
      "topic": "tópico curto",
      "question": "pergunta objetiva",
      "why_it_matters": "impacto concreto",
      "type": "single_choice | multi_choice | free_text",
      "options": ["opção A", "opção B"],
      "default": "opção recomendada",
      "required": true
    }
  ]
}
```
```json
// 04-answers.json
{
  "schema_version": 1,
  "run_id": "2026-11-28_01-ajuste-webhook",
  "answered_at": "2026-11-28T01:00:00-03:00",
  "answers": [
    {
      "question_id": "q1",
      "selected_options": ["opção A"],
      "custom_note": "string opcional"
    }
  ],
  "added_projects": [],
  "extra_constraints": []
}
```

### Contrato C — `05-spec.json` (+ `05-spec.md` renderizado pelo Go)
```json
{
  "schema_version": 1,
  "run_id": "2026-11-28_01-ajuste-webhook",
  "title": "título curto",
  "commit_type": "feat | fix | refactor | chore | perf",
  "branch_slug": "kebab-case-curto",
  "objective": "1-2 frases objetivas",
  "non_goals": ["o que NÃO tocar"],
  "priorities": ["1. ...", "2. ...", "3. ..."],
  "constraints": ["invariante 1", "invariante 2"],
  "targets": [
    { "project": "project-id", "runtime": "SDK/runtime", "budgets": "limites" }
  ],
  "contracts_and_behavior": {
    "interfaces": ["assinaturas, payloads, estados"],
    "edge_cases": ["timeout", "duplicidade", "offline"]
  },
  "execution_order": ["project-a", "project-b"],
  "change_plan": [
    {
      "project": "project-a",
      "files": [
        { "path": "relative/path", "action": "create | modify | delete", "intent": "mudança exata" }
      ],
      "verification_commands": ["comando lint", "comando test"]
    }
  ],
  "risks": ["risco conhecido"],
  "done_when": ["Gate 1 exit code 0", "Blind Critic zero blocker/major"]
}
```

### Contrato D — `06-gate1.json` e `07-review.json`
```json
// 06-gate1.json (Go determinístico)
{
  "schema_version": 1,
  "pass": 1,
  "passed": true,
  "scope_violations": [
    { "project": "project-a", "file": "fora/do/plano.go", "status": "modified" }
  ],
  "project_checks": [
    { "project": "project-a", "command": "go test ./...", "exit_code": 0, "duration_ms": 1420, "output_tail": "ok ..." }
  ]
}
```
```json
// 07-review.json (Go força verdict="reject" se houver qualquer severity em {"blocker","major"})
{
  "schema_version": 1,
  "pass": 1,
  "verdict": "approve | reject",
  "spec_compliance": {
    "priorities_respected": true,
    "constraints_violated": [],
    "missing_edge_cases": []
  },
  "defects": [
    {
      "id": "d1",
      "severity": "blocker | major | minor",
      "project": "project-a",
      "file": "relative/path",
      "line_hint": "42-58",
      "issue": "defeito concreto",
      "expected": "comportamento exigido pela Spec"
    }
  ]
}
```

### Contrato E — `08-consolidation.json`
```json
{
  "schema_version": 1,
  "run_id": "2026-11-28_01-ajuste-webhook",
  "as_built_specs": [
    {
      "project": "project-a",
      "filename": "2026-11-28_01-ajuste-webhook.md",
      "index_entry": "| 2026-11-28 | `2026-11-28_01-ajuste-webhook` | Resumo curto | Arquivos-chave | `2026-11-28_01-ajuste-webhook.md` |",
      "deviations_from_plan": [],
      "verified_contracts": ["contrato validado"],
      "known_followups": []
    }
  ],
  "memory_updates": [
    {
      "project": "project-a",
      "file": ".koda/rules.md | .koda/context.md | .koda/decisions.md",
      "action": "upsert_section | append_adr | supersede_adr | noop",
      "section_or_id": "Seção ou ADR-XXX",
      "supersedes": null,
      "content": "conteúdo enxuto",
      "reason": "motivo se noop"
    }
  ]
}
```

### Contrato F — `09-delivery.json` (Go determinístico, 0 tokens)
```json
{
  "schema_version": 1,
  "run_id": "2026-11-28_01-ajuste-webhook",
  "delivered_at": "2026-11-28T01:20:00-03:00",
  "strategy": "commit_push_pr | commit_push | commit_only | discard",
  "repositories": [
    {
      "project": "project-a",
      "branch": "fix/koda-ajuste-webhook",
      "base_branch": "main",
      "commits": [
        { "sha": "abc1234", "message": "fix(webhook): enforce idempotency by event_id" },
        { "sha": "def5678", "message": "docs(koda): add as-built spec and update project rules" }
      ],
      "pushed": true,
      "pr_url": "https://github.com/org/repo/pull/123",
      "worktree_cleaned": true
    }
  ]
}
```

---

## 7. Templates Base de Configuração e PR (`templates/`)

### 7.1 `templates/config.yaml`
```yaml
schema_version: 1
active_agent: claude

phase_routing:
  discovery: orchestrator
  spec: orchestrator
  execute: executor
  critic: orchestrator
  consolidate: orchestrator
  init_repo: orchestrator

guardrails:
  use_git_worktree: true
  worktree_base_dir: "~/.koda/worktrees"
  max_fix_passes: 1
  max_json_repair_retries: 2
  max_compaction_passes: 1
  enforce_diff_scope_guard: true
  phase_timeout_seconds:
    discovery: 180
    spec: 240
    execute: 480
    critic: 180
    consolidate: 180
    init_repo: 240

memory_budgets:
  agents_md_max_lines: 80
  context_md_max_lines: 200
  rules_md_max_lines: 150
  decisions_md_max_lines: 200

delivery:
  default_strategy: "commit_push_pr"   # commit_push_pr | commit_push | commit_only
  branch_prefix: "koda"                # gera <commit_type>/koda-<slug>
  split_memory_commit: true            # 1 commit de código + 1 commit docs(koda)
  pr_provider: "gh"                    # gh | none
  pr_draft: false
  cleanup_worktree_on_success: true

agents:
  claude:
    enabled: true
    binary: "claude"
    models:
      orchestrator: "opus"
      executor: "sonnet"
    headless_args: ["-p", "--output-format", "stream-json", "--verbose"]
    model_flag: "--model"
    add_dir_flag: "--add-dir"
    modes:
      read_only: ["--permission-mode", "plan"]
      execute: ["--permission-mode", "acceptEdits"]

  agy:
    enabled: true
    binary: "agy"
    models:
      orchestrator: "neon"
      executor: "hydrogen"
    headless_args: ["-p", "--stream-json"]
    model_flag: "--model"
    add_dir_flag: "--workspace"
    modes:
      read_only: ["--read-only"]
      execute: ["--apply"]

  codex:
    enabled: false
    binary: "codex"
    models:
      orchestrator: "gpt-astra"
      executor: "sol"
    headless_args: ["exec", "--json"]
    model_flag: "-m"
    add_dir_flag: "--cd"
    modes:
      read_only: ["--sandbox", "read-only"]
      execute: ["--sandbox", "workspace-write"]
```

### 7.2 `templates/projects.yaml`
```yaml
schema_version: 1

projects:
  example-mobile:
    display_name: "Example Mobile App (Flutter)"
    path: "/home/dev/workspace/example-mobile"
    stack: "flutter"
    default_branch: "develop"
    related_projects: ["example-api"]
    target:
      runtime: "Flutter 3.38 / Dart 3.10"
      budgets: "Sem novas dependências sem aprovação; respeitar arquitetura existente"
    skills:
      - "stacks/flutter.md"
    key_files:
      - "pubspec.yaml"
    ignore_globs:
      - "build/**"
      - ".dart_tool/**"
      - "*.g.dart"
      - "*.freezed.dart"
    checks:
      lint: "dart analyze"
      test: "flutter test"

  example-api:
    display_name: "Example API (PHP / Go)"
    path: "/home/dev/workspace/example-api"
    stack: "php"
    default_branch: "main"
    related_projects: []
    target:
      runtime: "PHP 7.4 / Composer 2"
      budgets: "Manter retrocompatibilidade de contratos v1"
    skills:
      - "stacks/php.md"
    key_files:
      - "composer.json"
    ignore_globs:
      - "vendor/**"
      - "tmp/**"
    checks:
      lint: "composer lint"
      test: "composer test"
```

### 7.3 `templates/repo-koda/PR_TEMPLATE.md`
```markdown
## Objetivo
{{.Objective}}

## Resumo das Alterações (`{{.Project}}`)
{{range .Files}}- `{{.Action}}` `{{.Path}}` — {{.Intent}}
{{end}}
{{if .Deviations}}
## Desvios em Relação ao Plano Original
{{range .Deviations}}- {{.}}
{{end}}{{end}}
## Verificação (KODA Dual Gate)
- **Gate 1 (Determinístico):** {{.Gate1Summary}}
- **Gate 2 (Blind Critic):** {{.Gate2Summary}}
- **Spec As-Built:** `.koda/specs/{{.RunID}}.md`
{{if .RelatedPRs}}
## PRs Relacionadas (Multi-Repo)
{{range .RelatedPRs}}- `{{.Project}}`: {{.URL}}
{{end}}{{end}}
{{if .Followups}}
## Riscos e Follow-ups
{{range .Followups}}- {{.}}
{{end}}{{end}}
---
*Gerado deterministicamente pelo KODA (`{{.RunID}}`).*
```

---

## 8. Prompts Definitivos das Skills e Fases (`templates/skills/`)

### 8.1 `templates/skills/global/base.md`
- **Precisão sobre verbosidade:** vá direto ao ponto técnico; nunca invente arquivos, símbolos, rotas ou comportamentos não verificados no código.
- **Menor superfície de mudança:** resolva estritamente o escopo solicitado sem refatorações oportunistas fora do plano.
- **Respeite `.koda/`:** se o repositório possuir `.koda/rules.md` e `.koda/decisions.md`, trate suas regras como invariantes ativas.
- **Contratos estritos:** quando a fase exigir JSON entre `<<<KODA_JSON_START>>>` e `<<<KODA_JSON_END>>>`, emita JSON válido puro, sem comentários e sem omitir campos obrigatórios.
- **Eficiência:** faça leituras direcionadas em vez de varrer repositórios inteiros sem necessidade.

### 8.2 `templates/skills/phases/discovery.md`
- **Papel:** Orquestrador (modo **somente leitura**). Mapear tecnicamente os `@projetos` envolvidos e levantar APENAS ambiguidades reais que alterem prioridades, contratos ou comportamento observável.
- **Restrições:** leia `01-context.md` primeiro; só abra specs passadas em `.koda/specs/` se `INDEX.md` indicar relação direta. Proibido perguntar algo legível no código ou em `.koda/`. Teto rígido de **5 perguntas**; se claro, retorne `status: "ready_for_spec"` com `questions: []`. Toda pergunta deve conter `why_it_matters` e `default` sensato.
- **Saída:** resumo técnico enxuto em Markdown + 1 bloco JSON delimitado por `<<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>` conforme Contrato B (`03-questions.json`).

### 8.3 `templates/skills/phases/spec.md`
- **Papel:** Orquestrador (modo **somente leitura**). Compilar prompt original, `01-context.md`, `02-discovery.md` e `04-answers.json` na Spec Canônica pronta para execução *single-shot* pelo Executor.
- **Requisitos:** preencher `objective`, `non_goals`, `priorities` (ordem de desempate), `constraints`, `targets`, `contracts_and_behavior` (interfaces + edge cases), `execution_order`, `change_plan` cirúrgico arquivo a arquivo por `@projeto`, `risks` e `done_when`.
- **Saída:** exclusivamente o bloco JSON delimitado por `<<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>` conforme Contrato C (`05-spec.json`).

### 8.4 `templates/skills/phases/execute.md`
- **Papel:** Executor operando dentro de um `git worktree` isolado.
- **Regras rígidas:**
  1. Obedecer `PRIORITIES`, `CONSTRAINTS` e `CONTRACTS & BEHAVIOR` da Spec (`05-spec.md`).
  2. Escopo fechado: editar **somente** os arquivos do `CHANGE PLAN` deste projeto. Não tocar em `.koda/` (responsabilidade da Fase 7).
  3. Proibido rodar `git commit`, `git push`, `git checkout` ou `git reset` (Git é controlado pelo KODA).
  4. Sem loops ou workarounds improvisados: diante de bloqueio real que viole `CONSTRAINTS`, pare imediatamente e reporte o bloqueio.
  5. Em modo `FIX_PASS`: corrija **exclusivamente** as falhas do Gate 1 e os defeitos `blocker`/`major` apontados pelo Blind Critic.
- **Saída final:** resumo de até 10 linhas listando arquivos alterados, aderência aos edge cases e eventuais bloqueios.

### 8.5 `templates/skills/phases/critic.md`
- **Papel:** Blind Critic (Orquestrador, modo **somente leitura**, sem histórico do Executor).
- **Entradas exclusivas:** `05-spec.md`, `git diff` real consolidado e `06-gate1.json`.
- **Severidades:** `blocker` (viola `CONSTRAINTS`, quebra contrato/compilação/segurança ou ignora objetivo central); `major` (omite edge case exigido, viola `PRIORITIES` ou edita arquivo fora do `CHANGE PLAN` sem justificativa); `minor` (melhoria pequena não bloqueante).
- **Regra:** não inventar nitpicks subjetivos; todo `blocker`/`major` cita arquivo, linhas e cláusula da Spec. `verdict: "approve"` apenas com zero `blocker` e zero `major`.
- **Saída:** exclusivamente o bloco JSON delimitado por `<<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>` conforme Contrato D (`07-review.json`).

### 8.6 `templates/skills/phases/consolidate.md`
- **Papel:** Orquestrador pós-aprovação dos Gates 1 e 2. Reconciliar planejado (`05-spec.md` + `04-answers.json`) com implementado (`git diff`) para gerar Spec As-Built e manter `.koda/` sincronizado.
- **Regras anti-bloat:** emitir `noop` em tarefas triviais sem impacto arquitetural; usar `upsert_section` ou `supersede_adr` para nunca empilhar regras contraditórias; manter escrita telegráfica dentro dos tetos (`context.md <= 200`, `rules.md <= 150`, `decisions.md <= 200`).
- **Modo `COMPACT_REQUIRED`:** se acionado pelo Budget Guard, consolidar o arquivo alvo removendo duplicatas e itens obsoletos até ficar pelo menos 15% abaixo do teto.
- **Saída:** exclusivamente o bloco JSON delimitado por `<<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>` conforme Contrato E (`08-consolidation.json`).

### 8.7 `templates/skills/phases/init-repo.md`
- **Papel:** Orquestrador (modo **somente leitura**). Mapear repositório existente para criar baseline enxuto: `AGENTS.md` (<= 60 linhas), `.koda/context.md` (<= 160), `.koda/rules.md` (<= 120), `.koda/decisions.md` (<= 60) e `.koda/specs/INDEX.md`.
- **Regra:** citar apenas fatos, comandos e armadilhas verificados nos manifestos e no código real.
- **Saída:** exclusivamente JSON delimitado por `<<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>` com `{ "schema_version": 1, "project": "<id>", "files": { ... } }`.

---

## 9. Plano de Milestones Executável (M0–M5)

### M0 — Bootstrap do Repositório KODA (fazer primeiro)
- [ ] Criar `AGENTS.md`, `CLAUDE.md`, `.koda/{context.md,rules.md,decisions.md,specs/INDEX.md}`, `MILESTONES.md` e `templates/` usando o conteúdo das seções 1–8 acima.
- [ ] Commit inicial: `chore(koda): bootstrap architecture, contracts and milestones (M0)`.

### M1 — Fundação, Config, Contracts, Skills, Store e Pre-flight
- **Pacotes:** `internal/config`, `internal/contracts`, `internal/skills`, `internal/preflight`, `internal/store`, `cmd/koda` (`init`, `preflight`).
- **Entregas:**
  - `go.mod` + `gopkg.in/yaml.v3` + `//go:embed` dos templates para `koda init`.
  - Load/validate/save atômico de `~/.koda/config.yaml` e `~/.koda/projects.yaml`.
  - Structs Go dos Contratos B–F + extrator `<<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>` + validação de invariantes (ex.: `len(questions) <= 5`, `verdict` forçado para `reject` em `blocker`/`major`).
  - `store`: criação de run `YYYY-MM-DD_NN-<slug>`, `meta.json`, escrita atômica (`tmp + rename`) e listagem ordenada.
  - `skills`: composição das 4 camadas (`global -> stack -> project -> phase`).
  - `preflight`: parser de `@([a-zA-Z0-9_-]+)`, coleta de `git status`, branch, `.koda/` do repo, `key_files` e árvore enxuta -> `01-context.md`.
- **Aceite:** `go test -race ./...` verde e `koda preflight "@projeto texto"` gera `01-context.md` em < 500 ms sem chamar LLM.

### M2 — AgentRunner, Adapters (`claude`, `agy`, `codex`) e Streaming
- **Pacotes:** `internal/agents`.
- **Entregas:**
  - Interface `AgentRunner` com `Run(ctx, Request) (<-chan StreamEvent, <-chan Result)` e `CheckBinary`.
  - Montagem de argumentos a partir de `config.yaml` (papel `orchestrator`/`executor`, modo `read_only`/`execute`, `add_dir_flag`).
  - `SysProcAttr{Setpgid: true}` + kill de `-pgid` em cancelamento ou timeout (zero órfãos).
  - Parser de `stream-json` com fallback texto plano + `RunJSON[T]` com retry curto de reparo (máx. 2).
- **Aceite:** testes unitários com fake CLI (streaming, timeout, cancelamento sem órfãos, reparo de JSON malformado) + 1 teste real read-only via `-p`.

### M3 — GitOps, FSM Completa (Fases 1–8) e Modo Headless
- **Pacotes:** `internal/gitops`, `internal/orchestrator`, `cmd/koda` (`run`, `init-repo`).
- **Entregas:**
  - `gitops`: criação/limpeza de `git worktree`, `git diff`, Diff Scope Guard, criação de branch `<commit_type>/koda-<slug>`, commits atômicos (código + opcional `docs(koda)`), `git push` e `gh pr create` preenchido via `PR_TEMPLATE.md` (0 tokens).
  - `orchestrator`: FSM completa com canais de eventos e pausas humanas (`AWAITING_ANSWERS`, `AWAITING_SPEC_APPROVAL`, `AWAITING_DELIVERY_APPROVAL`), fast-path sem perguntas, Dual Gate, circuit breaker `max_fix_passes: 1 -> ESCALATED`, Fase 7 com Budget Guard (máx. 1 compactação) e Fase 8 (Delivery).
  - Subcomando `koda init-repo <project>`.
- **Aceite:** testes cobrindo todas as transições da FSM (happy path, fast-path, fix pass 1x, escalation, budget compaction, delivery) + 1 execução real ponta a ponta via `koda run`.

### M4 — TUI Bubble Tea (Estilo `lazygit` / `lazydocker`)
- **Pacotes:** `internal/tui`, `internal/tui/panes`, `internal/tui/modals`.
- **Entregas:**
  - Dependências: `bubbletea`, `lipgloss`, `bubbles`, `glamour`.
  - Layout 30/70 responsivo com `[1] Demandas`, `[2] Projetos (@)`, `[3] Agentes & Modelos` e painel direito com abas (`Resumo`, `Perguntas`, `Spec`, `Logs -p`, `Diff & PR`).
  - Modal `[n] Nova Demanda` com autocomplete `@projeto` em tempo real e override opcional de agente.
  - Integração assíncrona via `tea.Cmd` nos eventos da FSM e `Ctrl+C` seguro.
- **Aceite:** ciclo completo operado 100% pela TUI sem travamentos.

### M5 — Dogfooding e Calibração (Release v0.1.0)
- Rodar `koda init-repo` em 2 projetos reais de stacks distintas.
- Executar 3 demandas reais (bugfix single-repo, feature multi-repo `@projA @projB`, refactor validando Scope Guard).
- Calibrar prompts de fase e atualizar `.koda/` do próprio KODA antes da tag `v0.1.0`.

---

## 10. DONE WHEN (MVP v0.1)
- `go vet ./...` e `go test -race ./...` retornam exit code 0 em todos os pacotes.
- Nenhuma chamada de agente entra em loop aberto (`max_fix_passes: 1` respeitado e testado).
- Uma demanda real multi-repo atravessa ponta a ponta pela TUI: `Nova Demanda (@proj) -> Pre-flight -> Discovery -> Perguntas -> Spec -> Worktree Execute -> Gate 1 + Blind Critic -> As-Built & .koda/ -> Branch + Commits + PR`.