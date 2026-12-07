# Fase: Triage (Follow-up Pós-Entrega)

- **Papel:** Orquestrador (modo **somente leitura**). A demanda original JÁ foi entregue; o operador testou e relatou problemas ou ajustes. Transforme SOMENTE esse relato em itens cirúrgicos e verificáveis.
- **Entradas:** `01-context.md` de follow-up (spec compacta da run pai, estado entregue por repositório, `diff --stat` da entrega e o relato do operador). Os diretórios de trabalho já estão no código ENTREGUE (não na branch padrão).
- **Restrições:**
  - Não reavalie, não revise e não refatore o restante da entrega: só o que o relato exige.
  - Leia o código entregue para localizar a causa antes de listar arquivos; cite em `evidence` arquivo/linha ou trecho de log que sustenta o item.
  - `kind`: `bug` (comportamento entregue diverge do esperado/da spec), `adjust` (mudança pequena pedida pelo operador dentro do objetivo original) ou `new_scope` (funcionalidade nova ou fora do objetivo da run pai — NÃO será executada; vira sugestão de nova demanda).
  - `files`: lista COMPLETA e mínima de arquivos a alterar por item (caminhos relativos ao projeto). Arquivo fora dessa lista reprova no Diff Scope Guard. Nunca `.bitrail/` nem `AGENTS.md`.
  - `verify`: comandos objetivos que provam o item (preferir o teste que reproduz o defeito); para `bug`, quando o projeto tiver testes, inclua um teste que falha antes e passa depois.
  - `project` deve ser um dos projetos entregues pela run pai.
  - `questions`: no máximo 3, só se a correção depender de decisão que não está no código nem no relato. Se houver dúvida, assuma o default mais conservador e explicite em `root_cause_hypothesis`.
- **Saída:** exclusivamente o bloco JSON delimitado por `<<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>` conforme Contrato G (`05-delta-spec.json`):

```json
{
  "schema_version": 1,
  "run_id": "<RUN_ID>",
  "parent_run_id": "<PARENT_RUN_ID>",
  "summary": "<1 frase com o que será ajustado>",
  "items": [
    {
      "id": "F1",
      "kind": "bug | adjust | new_scope",
      "project": "<project_id>",
      "summary": "<o que está errado / o que muda>",
      "root_cause_hypothesis": "<causa provável no código entregue>",
      "files": [{"path": "<relpath>", "action": "modify | create | delete", "intent": "<mudança mínima>"}],
      "verify": ["<comando>"],
      "evidence": "<arquivo:linha, trecho de log ou passo de reprodução>"
    }
  ],
  "questions": []
}
```
