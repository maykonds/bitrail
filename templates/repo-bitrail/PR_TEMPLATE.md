## Objetivo
{{.Objective}}

## Resumo das Alterações (`{{.Project}}`)
{{range .Files}}- `{{.Action}}` `{{.Path}}` — {{.Intent}}
{{end}}
{{- if .Deviations}}
## Desvios em Relação ao Plano Original
{{range .Deviations}}- {{.}}
{{end}}
{{- end}}
{{- if .DoneWhen}}
## Critérios de Aceite (QA / Done When)
{{range .DoneWhen}}- [x] {{.}}
{{end}}
{{- end}}
{{- if .QAScenarios}}
## Cenários de Teste (QA)
{{range .QAScenarios}}- [ ] {{.}}
{{end}}
{{- end}}
{{- if .EdgeCases}}
## Edge Cases Cobertos
{{range .EdgeCases}}- {{.}}
{{end}}
{{- end}}
{{- if .Risks}}
## Riscos Conhecidos
{{range .Risks}}- {{.}}
{{end}}
{{- end}}
## Verificação (BitRail Dual Gate)
- **Gate 1 (Determinístico):** {{.Gate1Summary}}
- **Gate 2 (Blind Critic):** {{.Gate2Summary}}
- **Spec As-Built:** `.bitrail/specs/{{.RunID}}.md`
{{if .RelatedPRs}}
## PRs Relacionadas (Multi-Repo)
{{range .RelatedPRs}}- `{{.Project}}`: {{.URL}}
{{end}}{{end}}{{if .Followups}}
## Riscos e Follow-ups
{{range .Followups}}- {{.}}
{{end}}{{end}}
---
*Gerado deterministicamente pelo BitRail (`{{.RunID}}`).*
