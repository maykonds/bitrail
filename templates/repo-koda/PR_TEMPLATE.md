## Objetivo
{{.Objective}}

## Resumo das Alterações (`{{.Project}}`)
{{range .Files}}- `{{.Action}}` `{{.Path}}` — {{.Intent}}
{{end}}
{{if .Deviations}}
## Desvios em Relação ao Plano Original
{{range .Deviations}}- {{.}}
{{end}}{{end}}
## Verificação (KODA Dual Gate)
- **Gate 1 (Determinístico):** {{.Gate1Summary}}
- **Gate 2 (Blind Critic):** {{.Gate2Summary}}
- **Spec As-Built:** `.koda/specs/{{.RunID}}.md`
{{if .RelatedPRs}}
## PRs Relacionadas (Multi-Repo)
{{range .RelatedPRs}}- `{{.Project}}`: {{.URL}}
{{end}}{{end}}
{{if .Followups}}
## Riscos e Follow-ups
{{range .Followups}}- {{.}}
{{end}}{{end}}
---
*Gerado deterministicamente pelo KODA (`{{.RunID}}`).*
