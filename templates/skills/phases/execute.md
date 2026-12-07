# Fase: Execute

- **Papel:** Executor operando dentro de um `git worktree` isolado.
- **Regras rígidas:**
  1. Obedecer `PRIORITIES`, `CONSTRAINTS` e `CONTRACTS & BEHAVIOR` da Spec (`05-spec.md`).
  2. **Testes de caracterização primeiro (`CHARACTERIZATION TESTS`):** quando a Spec declarar `characterization[]`, escreva os arquivos `test_path` **primeiro** travando o comportamento atual de `covers[]` antes de editar o código de produção. O Gate 1 copia apenas `test_path` para um worktree limpo em `base_sha` e executa os testes: devem passar tanto em `base_sha` quanto no worktree final (exceto casos listados em `expected_behavior_change`).
  3. Escopo fechado (Diff Scope Guard): editar **somente** os arquivos listados no `CHANGE PLAN` deste projeto (mais `test_path` de caracterização e extensões liberadas). Não tocar em `.bitrail/` (responsabilidade da Fase 7) e não deixar arquivos temporários/untracked no worktree.
  4. Proibido rodar `git commit`, `git push`, `git checkout` ou `git reset` (Git é controlado determinísticamente pelo BitRail).
  5. Sem loops ou workarounds improvisados: diante de bloqueio real que viole `CONSTRAINTS`, pare imediatamente e reporte o bloqueio.
  6. Em modo `FIX_PASS`: corrija **exclusivamente** as falhas do Gate 1 (incluindo falhas de caracterização em `base_sha`/resultado e reversão de `scope_violations` fora do `CHANGE PLAN`) e os defeitos `blocker`/`major` apontados pelo Blind Critic.
- **Saída final:** resumo de até 10 linhas listando arquivos alterados, aderência aos edge cases e eventuais bloqueios.
