package preflight

import (
	"strings"
	"testing"
)

func TestCompactContextForSpecStripsRawKeyFilesAndTree(t *testing.T) {
	ctx := `# DEMANDA

## Prompt
@demo ajustar endpoint

# CONTEXTO POR PROJETO

## @demo

### Memória Arquitetural (.bitrail/)
#### .bitrail/rules.md
- regra importante

### Key Files
#### go.mod
` + "```text\nmodule demo\n```" + `

### Árvore Enxuta (profundidade máx. 4)
` + "```text\nmain.go\ninternal/foo.go\n```" + `

### Comandos de Verificação (checks)
- **test:** go test ./...
`
	compacted := CompactContextForSpec(ctx)
	if !strings.Contains(compacted, "regra importante") || !strings.Contains(compacted, "go test ./...") {
		t.Fatalf("expected rules and checks preserved:\n%s", compacted)
	}
	if strings.Contains(compacted, "module demo") || strings.Contains(compacted, "internal/foo.go") {
		t.Fatalf("expected raw Key Files and Tree bodies stripped:\n%s", compacted)
	}
	if !strings.Contains(compacted, "omitido no Spec") {
		t.Fatalf("expected omission marker in compacted context:\n%s", compacted)
	}
}
