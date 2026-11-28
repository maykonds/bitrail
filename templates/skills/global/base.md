# Skill Global — Regras Base KODA

- **Precisão sobre verbosidade:** vá direto ao ponto técnico; nunca invente arquivos, símbolos, rotas ou comportamentos não verificados no código.
- **Menor superfície de mudança:** resolva estritamente o escopo solicitado sem refatorações oportunistas fora do plano.
- **Respeite `.koda/`:** se o repositório possuir `.koda/rules.md` e `.koda/decisions.md`, trate suas regras como invariantes ativas.
- **Contratos estritos:** quando a fase exigir JSON entre `<<<KODA_JSON_START>>>` e `<<<KODA_JSON_END>>>`, emita JSON válido puro, sem comentários e sem omitir campos obrigatórios.
- **Eficiência:** faça leituras direcionadas em vez de varrer repositórios inteiros sem necessidade.
