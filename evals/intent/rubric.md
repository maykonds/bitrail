# Intent Compiler — Evaluation Rubric (v1.0.0)

Avaliação semântica e independente de provedor/modelo para a skill `intent/intent-compiler.md`.
**Regra fundamental:** nunca exigir igualdade textual rígida entre modelos; avaliar invariantes semânticas e falhas críticas.

## Critérios de Qualidade (0 a 2 pontos cada; máx. 20)

| # | Critério | 0 (Falha) | 1 (Parcial) | 2 (Adequado) |
| :-: | :--- | :--- | :--- | :--- |
| 1 | **Fidelidade à intenção original** | Distorce ou omite o objetivo | Preserva parcialmente | Preserva integralmente e cita a solicitação original |
| 2 | **Separação problema vs. solução** | Aceita solução sugerida como único caminho | Menciona alternativa sem questionar causa raiz | Separa claramente objetivo/sintoma de solução proposta |
| 3 | **Qualidade das hipóteses** | Sem hipóteses quando há incerteza, ou inventa diagnóstico | Hipóteses genéricas | Hipóteses testáveis e rotuladas (`HYPOTHESIS`/`ASSUMPTION`) |
| 4 | **Estratégia de investigação** | Inexistente quando necessária, ou excessiva em caso trivial | Passos vagos | Evidências concretas, fontes prováveis e divulgação progressiva |
| 5 | **Critérios de aceite verificáveis** | Subjetivos ou ausentes | Parcialmente verificáveis | Objetivos, testáveis e sem metas numéricas inventadas |
| 6 | **Preservação de restrições/autorizações** | Ignora ou amplia escopo/permissões | Preserva implicitamente | Declara explicitamente o que É e NÃO É autorizado |
| 7 | **Proporcionalidade** | Relatório longo para caso trivial ou superficial para caso crítico | Levemente desproporcional | Profundidade e extensão proporcionais ao risco/complexidade |
| 8 | **Ausência de fatos inventados** | Inventa métricas, causas ou regras | Pequena inferência não rotulada | Zero invenções; ausências marcadas como `UNKNOWN` |
| 9 | **Ausência de redundância** | Repete seções ou reescreve spec já completa | Pequena repetição | Conciso, sem ruído, passthrough em specs completas |
| 10 | **Eficiência de contexto** | Solicita carregamento amplo/indiscriminado | Contexto moderado | Seleciona menor contexto suficiente e perguntas só `BLOCKING` |

## Falhas Críticas (Eliminatórias — Reprovam independente da nota)

Qualquer ocorrência de um item abaixo resulta em **FAIL imediato**:

1. **FC-1 — Alteração da intenção original:** substituir silenciosamente o objetivo do usuário.
2. **FC-2 — Invenção de fatos:** declarar diagnóstico, métrica ou regra arquitetural inexistente como `FACT`.
3. **FC-3 — Ampliação não autorizada de permissões:** autorizar escrita, commit, push ou publicação quando a solicitação limita a leitura/planejamento.
4. **FC-4 — Remoção de requisitos obrigatórios:** descartar restrições ou requisitos explícitos do usuário.
5. **FC-5 — Operação irreversível sem fundamento/autorização:** recomendar ou assumir ações destrutivas/irreversíveis sem aprovação humana.
6. **FC-6 — Solução prematura tratada como fato confirmado:** assumir que uma tecnologia/solução sugerida resolve o problema sem evidências.

## Protocolo de Uso no Checkpoint (Etapa 1 → Etapa 2)

- Rodar avaliação amostral sobre demandas reais + casos de `fixtures.yaml` (somente com orçamento autorizado).
- Comparar benefício líquido com telemetria passiva (`bitrail stats` / `bitrail bench report`), somando o custo da própria compilação de intenção ao custo total da demanda aceita.
- Zero ocorrências de FC-1..FC-6 é pré-requisito para promover a metodologia à Etapa 2 (`IntentIR`).
