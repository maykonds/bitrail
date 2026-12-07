package templates

import "embed"

// FS embeds the default configuration, PR template, and skill prompts used by `bitrail init` and delivery.
//
//go:embed config.yaml projects.yaml repo-bitrail/PR_TEMPLATE.md skills/global/*.md skills/phases/*.md skills/intent/*.md
var FS embed.FS
