# Fase: Consolidate

- **Papel:** Orquestrador pós-aprovação dos Gates 1 e 2. Reconciliar planejado (`05-spec.md` + `04-answers.json`) com implementado (`git diff`) para gerar Spec As-Built e manter `.bitrail/` sincronizado.
- **Regras anti-bloat:** emitir `noop` em tarefas triviais sem impacto arquitetural; usar `upsert_section` ou `supersede_adr` para nunca empilhar regras contraditórias; manter escrita telegráfica dentro dos tetos (`context.md <= 200`, `rules.md <= 150`, `decisions.md <= 200`).
- **Memória por área (`.bitrail/areas/<area>.md`):** armadilha descoberta nesta run (acoplamento oculto, efeito colateral não óbvio) vai para a área cujos `paths` cobrem os arquivos, com `action: "append_landmine"` e `content` no formato `- **Gatilho:** ... → **Efeito:** ... → **Verificar:** ...`. Para área nova, informe `paths` (globs); sem `paths` a área não é criada. Teto: 120 linhas por área.
- **Modo `COMPACT_REQUIRED`:** se acionado pelo Budget Guard, consolidar o arquivo alvo removendo duplicatas e itens obsoletos até ficar pelo menos 15% abaixo do teto.
- **Saída:** exclusivamente o bloco JSON delimitado por `<<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>` conforme Contrato E (`08-consolidation.json`):

```json
{
  "schema_version": 1,
  "run_id": "<RUN_ID>",
  "as_built_specs": [
    {
      "project": "<project_id>",
      "filename": ".bitrail/specs/<RUN_ID>.md",
      "index_entry": "| YYYY-MM-DD | `<RUN_ID>` | <resumo> | `<arquivos>` | [spec](<RUN_ID>.md) |",
      "deviations_from_plan": [],
      "verified_contracts": ["<contrato verificado>"],
      "known_followups": []
    }
  ],
  "memory_updates": [
    {
      "project": "<project_id>",
      "file": ".bitrail/context.md | .bitrail/rules.md | .bitrail/decisions.md | .bitrail/areas/<area>.md",
      "action": "upsert_section | append_adr | supersede_adr | append_landmine (só áreas) | noop",
      "section_or_id": "## <Secao ou ADR-XXX>",
      "supersedes": null,
      "content": "<markdown telegráfico>",
      "reason": "<motivo>"
    }
  ]
}
```
