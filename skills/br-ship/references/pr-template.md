# BitRail QA-Ready Pull Request Template

Fill sections concisely from the actual `git diff` and active Spec (omit optional sections if empty).

```markdown
## Objetivo
<1-3 frases claras descrevendo o problema resolvido ou comportamento entregue>

## Resumo das Alterações
- `<path/to/file>` — <mudança cirúrgica realizada>

## Critérios de Aceite (Done When)
- [x] <Critério verificado 1>
- [x] <Critério verificado 2>

## Cenários de Teste (QA)
- [ ] **Fluxo 1:** <Passo a passo para o QA reproduzir/validar> -> **Esperado:** <Resultado observável>
- [ ] **Fluxo 2 (Regressão/Borda):** <Cenário adjacente> -> **Esperado:** <Resultado observável>

## Edge Cases Cobertos
- <Caso de borda tratado e comportamento garantido>

## Riscos e Pontos de Atenção
- <Impacto em chamadores legados, migração, flag de ambiente ou limitação de teste local>

## Verificação Executada
- `<comando de lint/teste focado executado>` — OK
- **Blind Critic:** <Aprovado / Não acionado (mudança simples)>
```
