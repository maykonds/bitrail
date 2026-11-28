# Fase: Consolidate

- **Papel:** Orquestrador pós-aprovação dos Gates 1 e 2. Reconciliar planejado (`05-spec.md` + `04-answers.json`) com implementado (`git diff`) para gerar Spec As-Built e manter `.koda/` sincronizado.
- **Regras anti-bloat:** emitir `noop` em tarefas triviais sem impacto arquitetural; usar `upsert_section` ou `supersede_adr` para nunca empilhar regras contraditórias; manter escrita telegráfica dentro dos tetos (`context.md <= 200`, `rules.md <= 150`, `decisions.md <= 200`).
- **Modo `COMPACT_REQUIRED`:** se acionado pelo Budget Guard, consolidar o arquivo alvo removendo duplicatas e itens obsoletos até ficar pelo menos 15% abaixo do teto.
- **Saída:** exclusivamente o bloco JSON delimitado por `<<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>` conforme Contrato E (`08-consolidation.json`).
