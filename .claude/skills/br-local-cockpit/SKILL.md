---
name: br-local-cockpit
description: "Use ao alterar sugestões de @projeto e comandos /br-* no cockpit do BitRail. Exclui o autocomplete do shell e o terminal anexado."
---

## Referências
- 'internal/tui/app.go'
- 'internal/tui/suggestions.go'
- 'internal/tui/suggestions_test.go'
- 'cli/tui.py'
- 'internal/core/repo/registry.go'
- 'setup.ps1'
- 'setup.sh'

## Fluxo
- Siga App.updatePrompt → promptSuggestions → suggestionList.render. Separe a seleção de sugestões de selectedIdx, que aponta para uma demanda.
- Para comandos do kit, sincronize bitrailCommands com SKILL_SUGGESTIONS em cli/tui.py. Confira o nome em SkillNames de setup.ps1 e SKILLS de setup.sh.
- Para projetos, compare suggestionKey com ResolveProject. Priorize o alias exato antes dos prefixos e depois inclua as correspondências parciais.

## Armadilhas
- textinput.Position conta runas. Índices de bytes corrompem prompts acentuados. Preserve o sufixo ao editar uma menção no meio do texto.
- Enter envia quando o termo já está completo. Ao adicionar um prefixo compartilhado, teste tanto a conclusão parcial quanto o envio exato.

## Validação
- Na raiz, execute go test ./internal/tui -count=1. Verifique o filtro em 80×24 e o modo compacto em 80×12.
- No br, digite @, navegue com as setas e complete com Tab. Digite / e pressione Esc. O texto e a demanda anterior devem permanecer selecionáveis.
<!-- br-specialize b402696ffe3fa97b404e9b3984cb318eaf70b4618862649d32a6803da8aa7b18 458ed2b4b9439b747233f3b9b6d77914a3fc8dc5aba035e66abfb64d9cbb2e54 -->
