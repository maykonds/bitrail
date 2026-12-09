# BitRail — Decisões Arquiteturais (ADRs v2)

> **Histórico v1:** O orquestrador Go/Bubble Tea original (36,5 mil linhas e ADRs 001–018) está preservado integralmente na branch `archive/v1-go-orchestrator` e tag `v0.2.0-v1-archive`.

## ADR-201: Pivot Agent-Native (Aposentadoria do Wrapper Go e Gates Rígidos)
- **Contexto:** Em repositórios corporativos reais (ex.: Flutter legado), o wrapper `-p` single-shot e o Gate 1 determinístico travavam entregas por mutações automáticas de toolchain (`android/local.properties`), suítes de teste globais lentas/quebradas e latência excessiva em demandas triviais.
- **Decisão:** Eliminar 100% da camada wrapper/FSM/TUI e distribuir a metodologia BitRail como pacote nativo de Agent Skills (`br-*`) + subagente read-only para `claude`, `agy` e `codex`.
- **Consequência:** Zero latência em tarefas simples (cerimônia proporcional), adaptabilidade total do agente nativo a imprevistos de ambiente e manutenção reduzida a ~15 arquivos Markdown/stdlib.

## ADR-202: Auto-Setup Multi-CLI com Live-Link Sem Admin (`setup.ps1` / `setup.sh`)
- **Contexto:** Manter skills sincronizadas manualmente entre `~/.claude/`, `~/.gemini/config/`, `~/.codex/` e repositórios de equipe gera atrito de adoção.
- **Decisão:** Fornecer `setup.ps1` (usando NTFS Directory Junctions no modo `-Link`, que não exigem Administrador no Windows corporativo) e `setup.sh` (symlinks POSIX), além de `--project` (`.agents/skills/` + `.claude/`) e `--uninstall` cirúrgico pelo prefixo `br-*`.
- **Consequência:** Instalação/atualização em `< 1s` para uso pessoal ou compartilhado via Git na equipe.

## ADR-203: Blind Critic via Subagente Isolado Read-Only
- **Contexto:** Auto-revisão na mesma janela de conversa sofre de viés de confirmação.
- **Decisão:** `br-critic` delega obrigatoriamente a um subagente read-only limpo (`bitrail-critic` em Claude Code, `research` em Antigravity, review subagent em Codex) recebendo apenas Spec, `git diff`, `rules.md` e chamadores externos.
- **Consequência:** Preserva independência crítica da v1 sem precisar de orquestrador externo.

## ADR-204: Plumbing Determinístico 0-Token em Python Stdlib (`impact.py` & `check_memory.py`)
- **Contexto:** Cálculo de co-change no histórico Git e controle de linhas de `.bitrail/` são operações exatas que desperdiçariam tokens se feitas por LLM, mas exigir compilação Go atrapalha equipes multi-stack.
- **Decisão:** Embutir `impact.py` e `check_memory.py` usando apenas Python 3 stdlib + `git` (com fallback em comandos `git` puros documentado na skill).
- **Consequência:** Mapa de impacto em `< 1.5s` e proteção contra *context bloat* sem binários para compilar.
