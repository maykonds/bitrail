# Skill Global — Regras Base BitRail

- **Precisão sobre verbosidade:** vá direto ao ponto técnico; nunca invente arquivos, símbolos, rotas ou comportamentos não verificados no código.
- **Menor superfície de mudança:** resolva estritamente o escopo solicitado sem refatorações oportunistas fora do plano.
- **Respeite `.bitrail/`:** se o repositório possuir `.bitrail/rules.md` e `.bitrail/decisions.md`, trate suas regras como invariantes ativas.
- **Contratos estritos:** quando a fase exigir JSON entre `<<<BITRAIL_JSON_START>>>` e `<<<BITRAIL_JSON_END>>>`, emita JSON válido puro, sem comentários e sem omitir campos obrigatórios.
- **Eficiência:** faça leituras direcionadas em vez de varrer repositórios inteiros sem necessidade.
