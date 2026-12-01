package templates

import "embed"

// FS embeds the default configuration, PR template, and skill prompts used by `koda init` and delivery.
//
//go:embed config.yaml projects.yaml repo-koda/PR_TEMPLATE.md skills/global/*.md skills/phases/*.md skills/intent/*.md
var FS embed.FS
