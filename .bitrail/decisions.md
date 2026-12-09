# BitRail — Decisões Arquiteturais (ADRs v2)

> **Histórico v1:** O orquestrador Go/Bubble Tea original (36,5 mil linhas e ADRs 001–018) está preservado na branch `archive/v1-go-orchestrator` e tag `v0.2.0-v1-archive`.

## ADR-201: Pivot Agent-Native (Aposentadoria do Wrapper Go e Gates Rígidos)
- **Contexto:** Em repositórios corporativos reais (ex.: Flutter legado), o wrapper `-p` single-shot e o Gate 1 determinístico travavam entregas por mutações automáticas de toolchain (`android/local.properties`), suítes de teste globais lentas/quebradas e latência em demandas triviais.
- **Decisão:** Eliminar 100% da camada wrapper/FSM e distribuir a metodologia BitRail como pacote nativo de Agent Skills (`br-*`) + subagentes read-only para `claude`, `agy` e `codex`.
- **Consequência:** Zero latência em tarefas simples (cerimônia proporcional) e adaptabilidade total do agente nativo a imprevistos de ambiente.

## ADR-202: Auto-Setup Multi-CLI com Live-Link Sem Admin (`setup.ps1` / `setup.sh`)
- **Contexto:** Manter skills sincronizadas entre `~/.claude/`, `~/.gemini/config/`, `~/.codex/` e repositórios de equipe gera atrito.
- **Decisão:** Fornecer `setup.ps1` (NTFS Directory Junctions em `-Link`, sem exigir Administrador no Windows) e `setup.sh` (symlinks POSIX), com `--project` e `--uninstall` cirúrgico.
- **Consequência:** Instalação/atualização em `< 1s` para uso pessoal ou compartilhado via Git.

## ADR-203: Blind Critic via Subagente Isolado Read-Only
- **Contexto:** Auto-revisão na mesma janela de conversa sofre de viés de confirmação.
- **Decisão:** `br-critic` delega obrigatoriamente a um subagente read-only limpo (`bitrail-critic` em Claude, `research` em Antigravity, review subagent em Codex) recebendo apenas Spec, `git diff`, `rules.md` e chamadores externos.
- **Consequência:** Preserva independência crítica sem precisar de orquestrador externo.

## ADR-204: Plumbing Determinístico 0-Token em Python Stdlib (`impact.py` & `check_memory.py`)
- **Contexto:** Co-change no histórico Git e orçamento de linhas de `.bitrail/` são cálculos exatos que não devem gastar tokens nem exigir compilação Go.
- **Decisão:** Embutir `impact.py` e `check_memory.py` em Python 3 stdlib + `git`.
- **Consequência:** Mapa de impacto em `< 1.5s` e proteção contra *context bloat* sem binários compilados.

## ADR-205: Lançador Passthrough `br @projeto` + Roteamento Automático Dual-Model por Etapa
- **Contexto:** Abrir manualmente a pasta de cada projeto e alternar modelos entre planejamento/revisão (Forte) e execução (Rápido) gera atrito diário; no PowerShell, tokens `@projeto` sem aspas sofrem splatting nativo.
- **Decisão:** Criar `cli/br.py` com wrapper AST no PowerShell + Tab-Autocomplete, abrindo a sessão interativa no modelo **Executor (Rápido)** e fazendo burst automático para o modelo **Orchestrator (Forte)** nos subagentes `bitrail-architect` e `bitrail-critic` (além de `br plan @proj`).
- **Consequência:** Ergonomia `@projeto` multi-repo (`--add-dir`) e equilíbrio ótimo custo/velocidade/inteligência.

## ADR-206: Cockpit TUI Ultra-Leve & Auditoria Zero-Token de Sessões Nativas
- **Contexto:** Digitar prompts com autocomplete visual de `@projeto`/`/br-*`, trocar agente com 1 tecla (`a`) e saber quantas instruções humanas e quantos tokens/USD cada demanda e etapa consumiram traz visibilidade operacional valiosa — mas interceptar `stdout` do agente quebraria a experiência nativa.
- **Decisão:** Implementar `cli/tui.py` (ANSI Alternate Screen, 0 dependências externas, padrão `Stay: ON`) que **suspende a TUI e entrega 100% do TTY ao CLI oficial** (estilo `lazygit` -> `nvim`), e ao retorno lê em `< 30ms` os JSONLs nativos em disco (`cli/telemetry.py`, deduplicando `requestId`/`step_index`/`response_id` e subagentes) para persistir turnos, tokens por etapa e custo estimado em `~/.config/bitrail/ledger.jsonl` com suporte a `Resume (r)`.
- **Consequência:** Fluidez visual e auditoria exata por demanda/etapa com zero interferência na sessão interativa do agente.
