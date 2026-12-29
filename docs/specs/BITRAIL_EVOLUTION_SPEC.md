# BitRail Evolution Spec — Autonomous Control Plane & Live Session Multiplexer

## 1. Objetivo e Princípio Arquitetural

Evoluir o BitRail de um disparador sequencial de CLIs para um **Control Plane local (Outer Loop)** focado em:
1. **Zero fricção no prompt:** o desenvolvedor descreve o problema/objetivo; o BitRail infere automaticamente lane, modelo, skills, mapeamento de legado, blind critic e sync de memória.
2. **Padronização do time via Repo-as-Authority:** cada repositório carrega sua própria configuração, arquitetura viva, índices de memória e gates de validação — eliminando setup manual por máquina.
3. **Execução paralela com monitoramento live:** rodar múltiplas demandas simultâneas sem abrir novos terminais, com attach/detach instantâneo nas sessões de CLI e isolamento via `git worktree`.

### Fronteira de Responsabilidade (Não Reinventar a Roda)
- **Inner Loop (CLIs nativos: `agy`, `claude`, `codex`, etc.):** leitura/edição de código, tool calling, MCPs, compactação de janela de contexto.
- **Outer Loop (BitRail):** bootstrap de projeto, triagem/roteamento de política, isolamento de worktree, multiplexação PTY/sessões, máquina de estados (FSM), verification gates determinísticos, blind critic e sincronização automática de memória pós-demanda.

---

## 2. Arquitetura Alvo (Core Engine + Thin Clients)

Para suportar a TUI atual (Bubble Tea) e viabilizar futuramente uma Web UI local (`bitrail ui` via `go:embed` + HTTP/SSE) sem reescrever regras de negócio, o núcleo deve ser **100% desacoplado da interface**:

- `internal/core` (Engine): FSM de demandas, Policy Router, Worktree Manager, Session/PTY Manager, Verification Gate Runner, Post-Demand Memory Sync e Event Bus interno. **Proibido importar Bubble Tea ou pacotes de UI aqui.**
- `internal/store`: Persistência local em SQLite (modo WAL) para estado das demandas, sessões, histórico, métricas de retry e `session_id` dos CLIs.
- `internal/adapters`: Drivers declarativos para cada CLI (`AgentAdapter`), configuráveis por perfil/modelo, sem flags hardcoded espalhadas pela engine.
- `internal/tui`: Thin client em Bubble Tea consumindo eventos do Event Bus (Cockpit Live, Inspector de logs, Attach/Detach de PTY, Override rápido de plano).
- `internal/server` *(futuro/preparado)*: API HTTP + SSE expondo exatamente o mesmo `core` e Event Bus para a Web UI local.

---

## 3. Requisitos Funcionais

### RF-01: Auto-Bootstrap e Validação de Projeto (Repo-as-Authority)
Ao selecionar um projeto ou referenciá-lo no prompt (`@projeto`), o BitRail deve executar um **Health Check automático** antes de iniciar qualquer demanda:
- Verificar presença e versão de schema de:
  - `.bitrail/config.yaml` (stack, flag `legacy`, comandos de gate, políticas de risco/modelo);
  - `AGENTS.md` (ou diretrizes oficiais do repositório);
  - Índice/mapa de memória arquitetural (ex: `.bitrail/memory/`).
- **Se não inicializado ou obsoleto:** acionar automaticamente o fluxo idempotente `bootstrap` (com confirmação rápida ou modo auto) que:
  1. Inspeciona a árvore do repositório, detecta stack(s) e sugere comandos reais de `lint`, `test` e `build`;
  2. Gera o mapa arquitetural inicial e o `.bitrail/config.yaml`;
  3. Deixa os artefatos prontos para versionamento no Git do projeto, garantindo que qualquer membro do time que clone o repo herde o mesmo padrão automaticamente.

### RF-02: Auto-Triage & Policy Router (Fim das Declarações Manuais)
O usuário **não** deve precisar escrever no prompt a lane (`fast`/`plan`), qual modelo usar, se é apenas inspeção, se precisa mapear legado ou exigir `blind critic`.

Antes de despachar para o executor, um estágio **Pre-Flight Triage** (regras determinísticas baseadas nos metadados do repo + classificação leve de intenção/risco) calcula automaticamente o `ExecutionPlan`:

1. **Detecção de Lane:**
   - `inspect`: perguntas, auditorias, investigação de bugs ou pedidos de análise (somente leitura; não cria worktree nem dispara memory-sync).
   - `fast`: ajustes pontuais, baixo risco, escopo estreito em 1 projeto sem toque em áreas críticas.
   - `plan`: features, refatorações, projetos `legacy: true` ou alterações com impacto médio/alto (gera blueprint enxuto + checkpoint de aprovação).
   - `cross`: demanda referencia 2 ou mais `@projetos` (gera primeiro um contrato de interface compartilhado antes de despachar workers paralelos por repositório).
2. **Ativação Automática de Skills e Guardrails:**
   - `legacy-impact-map`: ligado automaticamente quando o projeto alvo tem `legacy: true` ou alto acoplamento declarado no `.bitrail/config.yaml`.
   - `blind-critic`: ligado automaticamente quando a demanda é classificada como complexa/crítica (ex: lane `plan`/`cross`, caminhos sensíveis declarados em `critical_paths`, ou diff acima de limite configurado). Deve rodar em **sessão isolada** recebendo apenas a spec/objetivo + `git diff` final (sem o viés conversacional da sessão que escreveu o código).
   - `memory-sync`: ligado automaticamente em todas as lanes de escrita (`fast`, `plan`, `cross`).
3. **Model Routing Automático:**
   - Mapeia papéis lógicos (`triage`, `architect`, `executor`, `critic`, `librarian`) para o CLI/modelo configurado no perfil global ou do projeto, permitindo usar modelos mais fortes para planejamento/crítica e modelos mais rápidos para execução ou triagem.
4. **UX de Transparência com Override em 1 Tecla:**
   - Ao enviar o prompt, o BitRail exibe um resumo de 1 linha do plano inferido (ex: `[auto: plan | legacy-map + blind-critic + gates + mem-sync | worktree]`) com opção rápida de override (ex: forçar `fast` ou desligar `blind-critic`) antes/durante a confirmação — sem obrigar o usuário a digitar flags no texto.

### RF-03: Isolamento por `git worktree` e Paralelismo Nativo
- Toda demanda de escrita (`fast`, `plan`, `cross`) cria um `git worktree` dedicado (ex: `.bitrail/worktrees/<demand-id>` ou diretório central configurável) em uma branch própria.
- Permite rodar N demandas simultâneas no mesmo repositório ou em projetos distintos sem travar o diretório principal, sem conflito de arquivos e sem quebrar caches locais.
- Cleanup automatizado de worktrees concluídos/abortados com segurança (verificando se há alterações não commitadas antes de remover).

### RF-04: Gerenciamento Live de Sessões e Attach/Detach (PTY Multiplexing)
Substituir o redirecionamento bloqueante do terminal principal por um **SessionManager baseado em PTY** (ex: `creack/pty` + controle de process group):
- Cada demanda em execução roda em um PTY gerenciado em background pelo BitRail, capturando stream de saída em ring buffer + arquivo de log por sessão.
- **Attach / Detach instantâneo:**
  - Do Cockpit do BitRail, o usuário pressiona `Enter` (ou atalho dedicado) para fazer **attach** interativo direto ao TTY do CLI rodando aquela demanda (para responder perguntas, interagir ou inspecionar ao vivo).
  - Um atalho de escape dedicado e configurável (padrão sugerido: `Ctrl+\` ou `Ctrl+]`, evitando colisão com Zellij e tmux) faz **detach imediato**, devolvendo o usuário ao Cockpit do BitRail enquanto o CLI continua executando em background sem interrupção.
  - Do Cockpit, o usuário pode iniciar novas demandas em paralelo, alternar entre sessões ativas ou encerrar processos com cancelamento limpo (`SIGTERM` no process group, fallback `SIGKILL`).
- **Cockpit Live (Mission Control):**
  - Lista de demandas ativas/pausadas/concluídas mostrando: ID, projeto(s), lane, fase atual da FSM (`bootstrapping`, `triaging`, `mapping`, `awaiting_approval`, `executing`, `verifying`, `blind_critic`, `syncing_memory`, `done`, `blocked`), tempo decorrido e indicador de necessidade de input humano.
  - Painel lateral/inferior com tail live da sessão selecionada.
  - Notificações push (desktop via `notify-send` e/ou alerta OSC no terminal/Zellij) **somente** quando uma sessão concluir, precisar de aprovação/input ou estourar o circuit breaker.

### RF-05: Verification Gates Determinísticos com Circuit Breaker
- Após a fase de execução, o BitRail roda automaticamente os comandos determinísticos definidos em `.bitrail/config.yaml` dentro do worktree da demanda (ex: `go test ./...`, `flutter analyze`, lint, build).
- **Loop com Circuit Breaker:** se um gate falhar, o BitRail extrai apenas o trecho relevante do `stderr`/erro e injeta de volta na sessão do agente (usando `Resume` via `session_id`), respeitando um limite rígido (padrão: `max_retries: 2` ou `3`).
- Esgotadas as tentativas, a demanda muda para status `blocked`, dispara notificação e aguarda intervenção humana (sem queimar tokens em loop infinito).

### RF-06: Sincronização Automática de Memória e Diretrizes Pós-Demanda
Ao finalizar uma demanda de escrita (após gates aprovados e blind critic resolvido):
1. O BitRail calcula o `git diff --stat` e os arquivos/módulos alterados.
2. Verifica se houve impacto arquitetural, novas convenções, contratos de API, módulos ou mudanças em áreas indexadas.
3. Dispara automaticamente o agente no papel `librarian` (escopo restrito apenas aos arquivos de memória/diretrizes do repo) para:
   - Atualizar mapas de módulos/arquitetura e índices de memória afetados;
   - Registrar decisões relevantes/armadilhas descobertas (especialmente em projetos legado);
   - Em demandas `cross`, propagar o resumo atualizado do contrato compartilhado para a memória de todos os repositórios envolvidos.
4. As alterações de documentação/memória ficam visíveis no diff final da branch antes do PR/merge.

---

## 4. Contrato Declarativo no Repositório (`.bitrail/config.yaml`)

```yaml
schema_version: 1
project:
  name: "exemplo-api"
  stack: ["go"] # ou ["flutter", "dart"], ["php", "zend1"]
  legacy: false
  critical_paths:
    - "internal/payments/**"
    - "migrations/**"

memory:
  guidelines_file: "AGENTS.md"
  index_dir: ".bitrail/memory"
  auto_sync_on_finish: true

gates:
  max_retries: 2
  commands:
    - name: "vet"
      cmd: "go vet ./..."
    - name: "test"
      cmd: "go test ./..."

routing:
  default_lane: "auto"
  blind_critic:
    mode: "auto" # auto | always | off
    diff_lines_threshold: 250
  models:
    # Mapeamento opcional por papel (fallback para config global do BitRail)
    triage: "fast"
    architect: "strong"
    executor: "balanced"
    critic: "strong"
    librarian: "fast"
```

---

## 5. Roadmap Sugerido em Fases (Incremental, sem Big Bang)

- **M0 — Auditoria & Gap Analysis (Somente Leitura):** Mapear o código atual do BitRail contra esta spec, identificar acoplamentos com Bubble Tea, como `lanes`/`skills` funcionam hoje e como o CLI é invocado atualmente.