# KODA — Knowledge-Oriented Dev Agent

> **Resumo da Proposta:** O **KODA** é um orquestrador de desenvolvimento *spec-driven* em **Go** com TUI estilo `lazygit`/`lazydocker` (Bubble Tea) que coordena agentes CLI locais (`claude`, `agy`, `codex`) em modo *headless* (`-p` *single-shot*). Em vez de depender de chats longos, loops autônomos imprevisíveis ou contexto opaco, o KODA conduz cada demanda por uma máquina de estados determinística com **handoff versionado em disco**, **execução isolada em `git worktree`**, **verificação por Dual Gate (checks determinísticos + Blind Critic)**, **memória arquitetural viva (`.koda/`)** e **entrega Git/PR 100% determinística (0 tokens)**.

---

## Por que o KODA?

> **Filosofia Central:** *KODA is not designed to maximize the use of AI. It is designed to minimize the intelligence required to deliver correct software.*

- **Eficiência de tokens e previsibilidade:** pre-flight local em Go (< 500 ms, 0 tokens), chamadas `-p` *single-shot* sem histórico inflado e entrega Git/PR determinística (0 tokens).
- **Zero loops autônomos abertos:** *circuit breaker* rígido (`max_fix_passes: 1`); falhas persistentes escalam para decisão humana (`ESCALATED`) em vez de queimar tokens em ciclos improdutivos.
- **Segurança e isolamento por padrão:** fases de análise (`Discovery`, `Spec`, `Blind Critic`, `Init-Repo`) rodam em modo `read-only`; edições ocorrem em `git worktree` isolado por `@projeto`, protegidas por *Diff Scope Guard* e checkpoints humanos explícitos.
- **Dual-Model Routing + Blind Critic:** modelo mais forte (`orchestrator`) planeja, especifica, revisa e consolida; modelo mais rápido (`executor`) implementa. O *Blind Critic* avalia apenas `05-spec.md`, `git diff` e `06-gate1.json`, eliminando viés de confirmação.
- **Memória arquitetural viva sem *context bloat*:** cada repositório mantém `.koda/{context,rules,decisions}.md` e `.koda/specs/INDEX.md` com divulgação progressiva e *Budget Guard* de linhas.
- **100% auditável e retomável:** todo artefato de cada demanda é persistido atomicamente em `~/.koda/runs/YYYY-MM-DD_NN-<slug>/`.

---

## Fluxo de Execução (FSM — Fases 1 a 8)

```text
@projeto(s) + prompt
   │
   ▼
1. PREFLIGHT (Go, 0 tokens) ─────────► 01-context.md
   │
   ▼
2. DISCOVERY (Orquestrador, read-only) ► 02-discovery.md + 03-questions.json
   │
   ├─► 3. AWAITING_ANSWERS (Humano) ──► 04-answers.json  (pulado se ready_for_spec)
   ▼
4. SPEC (Orquestrador, read-only) ────► 05-spec.json + 05-spec.md
   │
   ├─► AWAITING_SPEC_APPROVAL (Humano: aprovar / revisar / cancelar)
   ▼
5. EXECUTE (Executor em git worktree) ► 06-execution.log
   │
   ▼
6. DUAL GATE
   ├─ Gate 1 (Go: checks + Diff Scope Guard) ──► 06-gate1.json
   └─ Gate 2 (Blind Critic, read-only) ────────► 07-review.json
   │   └─ Falha: máx. 1 FIX_PASS ──► falha persistente -> ESCALATED
   ▼
7. CONSOLIDATE (Orquestrador) ────────► Spec As-Built + .koda/ + Budget Guard
   │
   ├─► AWAITING_DELIVERY_APPROVAL (Humano: estratégia Git/PR)
   ▼
8. DELIVERY (Go, 0 tokens) ───────────► Branch, commits atômicos, push e gh pr create -> DONE
```

---

## Agentes CLI Suportados

O KODA atua sobre os CLIs já instalados localmente (sem SDK próprio de LLM), roteando dois papéis por provedor:

| Agente (`config.yaml`) | Papel `orchestrator` | Papel `executor` |
| --- | --- | --- |
| `claude` | `opus` | `sonnet` |
| `agy` | `neon` | `hydrogen` |
| `codex` | `gpt-astra` | `sol` |

---

## Pré-requisitos e Instalação

- **Go** `1.24+`
- **Git** (com suporte a `git worktree`)
- Pelo menos um agente CLI suportado no `PATH` (`claude`, `agy` ou `codex`)
- **GitHub CLI (`gh`)** *(opcional, necessário apenas para estratégia `commit_push_pr`)*

### Compilar e inicializar

```bash
go build ./cmd/koda
./koda init
```

O comando `koda init` cria `~/.koda/` com templates padrão (`config.yaml`, `projects.yaml`, `repo-koda/PR_TEMPLATE.md` e `skills/`).

---

## Uso Rápido

### 1. Abrir a TUI interativa (padrão)

```bash
koda
# ou
koda tui
```

**Principais atalhos da TUI:**
- `1` / `2` / `3` / `4` (ou `Tab`): alternar foco entre `[1] Demandas`, `[2] Projetos (@)`, `[3] Agentes & Modelos` e o painel de detalhes
- `[` / `]`: alternar abas (`Resumo`, `Perguntas`, `Spec`, `Logs -p`, `Diff & PR`)
- `n`: abrir modal **Nova Demanda** (com autocomplete de `@projeto`)
- `a` / `e` / `d` (no painel `[2]`): adicionar, editar ou excluir projetos em `projects.yaml`
- `?`: ajuda completa de atalhos | `Ctrl+C`: cancela run ativa (`kill -pgid`) ou encerra a TUI

### 2. Comandos CLI (*headless*)

```bash
# Inicializa ~/.koda/
koda init [--force] [--home <dir>]

# Gera AGENTS.md e baseline .koda/ em um projeto já registrado (read-only)
koda init-repo [--agent <nome>] [--force] <projeto>

# Executa apenas o pre-flight determinístico (< 500 ms, 0 tokens)
koda preflight "@projeto ajustar validação de webhook"

# Executa o fluxo completo (Fases 1-8) em modo CLI (com perfil opcional: inspect|fast|standard|strict)
koda run [--agent <nome>] [--profile inspect|fast|standard|strict] [--auto-approve] [--strategy commit_push_pr|commit_push|commit_only|discard] "@projeto ajustar validação de webhook"

# Experimental (Etapa 1): compila uma intenção informal em Engineering Brief (somente leitura, sem iniciar run)
koda intent [--agent <nome>] [--effort low|medium|high] [--out brief.md] "A aplicação está lenta, implemente Redis."

# Telemetria e benchmark passivo offline (0 tokens)
koda stats [run_id]
koda bench report [--json]
```

---

## Workspace Local (`~/.koda/`) e Memória Viva (`.koda/`)

- **Workspace global (`~/.koda/`):**
  - `config.yaml` — agente ativo, modelos, timeouts e limites da FSM
  - `projects.yaml` — registro de `@projetos`, diretórios, `key_files` e comandos de verificação
  - `skills/` — composição em 4 camadas (`global -> stack -> project -> phase`)
  - `worktrees/<run_id>/<projeto>/` — worktrees isolados de execução
  - `runs/YYYY-MM-DD_NN-<slug>/` — trilha completa (`meta.json`, `01-context.md` até `09-delivery.json`)
- **Memória viva no repositório-alvo (`.koda/`):**
  - `AGENTS.md` (≤ 80 linhas), `.koda/context.md` (≤ 200), `.koda/rules.md` (≤ 150), `.koda/decisions.md` (≤ 200) e `.koda/specs/INDEX.md`

---

## Estrutura do Repositório

```text
cmd/koda/              Entrypoint CLI (tui, init, preflight, run, init-repo)
internal/config/       Carga, validação e gravação atômica de config.yaml e projects.yaml
internal/contracts/    Contratos JSON (A–F), extrator <<<KODA_JSON_START>>> e renderização de spec
internal/skills/       Compositor de skills em 4 camadas
internal/preflight/    Parser @projeto e coleta determinística de contexto (0 tokens)
internal/store/        Gestão de ~/.koda/runs/ com escrita atômica (tmp + rename)
internal/agents/       AgentRunner, adapters (claude, agy, codex), isolamento de processos e streaming
internal/gitops/       git worktree, Diff Scope Guard, branches, commits atômicos, push e gh pr create
internal/orchestrator/ FSM determinística (Fases 1–8), circuit breakers, InitRepo e Budget Guard
internal/tui/          Interface Bubble Tea desacoplada do motor via canais tipados
templates/             Templates embutidos via //go:embed para koda init
```

---

## Desenvolvimento e Validação

```bash
go vet ./...
go test -race ./...
go build ./cmd/koda
```

Para detalhes arquiteturais, invariantes e ADRs, consulte [.koda/context.md](.koda/context.md), [.koda/rules.md](.koda/rules.md), [.koda/decisions.md](.koda/decisions.md) e [MILESTONES.md](MILESTONES.md).
