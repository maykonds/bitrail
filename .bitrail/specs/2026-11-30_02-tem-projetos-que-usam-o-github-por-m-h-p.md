# SPEC — Per-project PR provider (gh/tea) with auto-detection by origin host (`2026-11-30_02-tem-projetos-que-usam-o-github-por-m-h-p`)

- **Commit Type:** `feat`
- **Branch Slug:** `pr-provider-gh-tea-auto`
- **Execution Order:** koda

## OBJECTIVE
Delivery opens PRs on GitHub (gh) or Gitea (tea) per project: projects.yaml gains an optional pr_provider (auto|gh|tea|none) that overrides delivery.pr_provider; 'auto' resolves deterministically from the origin remote host (github.com -> gh, host in delivery.gitea_hosts -> tea, otherwise explicit error); the required CLI binary (delivery.gh_binary / delivery.tea_binary, defaults 'gh'/'tea') is checked with exec.LookPath before any commit; tea PRs are created via `tea pr create` with a 'WIP: ' title prefix when pr_draft is true; existing configs keep working unchanged.

## NON-GOALS
- Gitea REST API / token management in BitRail (the user's existing `tea login` is reused)
- Configurable command templates per provider
- Editing pr_provider in the TUI project modal (YAML-only; the modal already preserves unknown fields via BaseConfig)
- Calling `gh auth status` / `tea login list` or any network probe to detect the forge
- GitLab or other forges
- Changes to the 09-delivery.json contract (pr_url stays as is)
- Changes to .bitrail/ files, README.md or cmd/bitrail/main.go

## PRIORITIES
- Determinism and 0 tokens in delivery (ADR-006): resolution uses only `git remote get-url origin`, config and exec.LookPath
- Backward compatibility: empty project pr_provider + global 'gh' behaves exactly as today
- Fail fast: provider resolution and CLI presence are verified for every project before the first commit/push
- Minimal change surface: config, gitops and the fsm delivery wiring only

## CONSTRAINTS
- internal/orchestrator must not import bubbletea or lipgloss
- All PR creation stays in internal/gitops (ADR-006); no LLM involvement
- Subprocesses run with exec.CommandContext so cancellation still applies
- No new Go module dependencies
- Config.Clone / ProjectsFile.Clone are YAML round-trip based: every new field must carry a yaml tag
- Do not touch .bitrail/, AGENTS.md or files outside change_plan

## TARGETS
- **`bitrail`** — Runtime: Go 1.22+ (go.mod), Linux/macOS/Windows | Budgets: No new dependencies; go vet ./... and go test -race ./... must pass; go build ./cmd/bitrail must succeed

## CONTRACTS & BEHAVIOR
### Interfaces
- config.DeliveryConfig gains: GiteaHosts []string `yaml:"gitea_hosts,omitempty"`, GHBinary string `yaml:"gh_binary,omitempty"`, TeaBinary string `yaml:"tea_binary,omitempty"`. Config.Validate accepts delivery.pr_provider in {gh, tea, auto, none} (was gh|none).
- config.ProjectConfig gains: PRProvider string `yaml:"pr_provider,omitempty"`. ProjectsFile.Validate accepts '' (inherit), auto, gh, tea, none; anything else -> error `project %q: pr_provider invalid: %q`.
- func (p ProjectConfig) EffectivePRProvider(global string) string — returns trimmed p.PRProvider if non-empty, else trimmed global, else "gh".
- func (d DeliveryConfig) PRBinary(provider string) string — gh -> GHBinary or "gh"; tea -> TeaBinary or "tea"; other -> "".
- New internal/gitops/prprovider.go: func OriginHost(ctx context.Context, repoDir string) (string, error) runs `git remote get-url origin` and returns the lowercase hostname (port and userinfo stripped) for https://, http://, ssh://user@host[:port]/..., git://, and scp-like user@host:owner/repo URLs; error if no origin or unparseable.
- func ResolvePRProvider(ctx context.Context, repoDir, provider string, giteaHosts []string) (string, error) — gh/tea/none returned as-is; auto: host == github.com -> gh; host matches an entry of giteaHosts (case-insensitive, entry port/scheme stripped the same way) -> tea; otherwise error `pr_provider auto: origin host %q is not github.com and is not listed in delivery.gitea_hosts; set pr_provider (gh|tea|none) for the project`.
- func CheckPRBinary(provider, binary string) (string, error) — for gh/tea runs exec.LookPath(binary) and returns the resolved path; error `%s CLI not found (%q): install it or set delivery.%s_binary` ; provider none -> ("", nil).
- gitops.DeliverRequest: PRProvider comment becomes `gh | tea | none` (already resolved, never auto); new field TeaBinary string (defaults to "tea"). Deliver: when Strategy == commit_push_pr and PRProvider in {gh, tea}, CheckPRBinary runs before any staging/commit; PRProvider not in {gh, tea, none} -> error before commits.
- createPullRequestTea(ctx, workDir, req): runs `<tea> pr create --head <branch> --title <title> --description <body>` plus `--base <BaseBranch>` when set, cwd = workDir (tea infers the repo from the git remote). With PRDraft the title becomes 'WIP: ' + title (no double prefix if it already starts with 'WIP:'). The URL is the last http(s):// token found in stdout (scan lines from the end; trim punctuation); empty string if none. Error format: `tea pr create: %w (<stderr>)`.
- orchestrator fsm.go delivery: when strategy == commit_push_pr, before the per-project delivery loop, resolve every project in execution order: provider := projCfg.EffectivePRProvider(cfg.Delivery.PRProvider); resolved := gitops.ResolvePRProvider(ctx, repoDir, provider, cfg.Delivery.GiteaHosts); gitops.CheckPRBinary(resolved, binary). Binary for gh = deps.GHBinary if non-empty (test override) else cfg.Delivery.PRBinary("gh"); tea = cfg.Delivery.PRBinary("tea"). Any error aborts delivery before any commit as `deliver @%s: %w`. Emit EventLog per project: `PR provider: <resolved> (<configured>)`. DeliverRequest gets PRProvider = resolved, GHBinary and TeaBinary filled.
- templates/config.yaml documents pr_provider: gh | tea | auto | none, gitea_hosts: [], gh_binary/tea_binary (commented defaults). templates/projects.yaml documents an optional per-project pr_provider example (commented).

### Edge Cases
- Project pr_provider empty and global 'gh' -> identical to current behavior (no remote lookup; gh binary still checked only for commit_push_pr).
- Strategy commit_push / commit_only / discard -> no provider resolution and no CLI lookup (missing gh/tea does not break them).
- auto with no 'origin' remote -> fail-fast error before commits.
- scp-like origin `git@gitea.example.com:org/repo.git` and `ssh://git@gitea.example.com:2222/org/repo.git` both resolve host gitea.example.com.
- gitea_hosts entry given as `https://gitea.example.com:3000/` or `Gitea.Example.com` still matches host gitea.example.com.
- github.com with uppercase or `www.github.com`? Only exact github.com (case-insensitive) maps to gh; GitHub Enterprise must be set explicitly with pr_provider: gh.
- SSH host aliases from ~/.ssh/config (e.g. `git@my-gitea:org/repo`) match only if the alias is listed in gitea_hosts — documented in the template comment.
- Multi-project run where project B fails resolution -> no project is committed or pushed (resolution loop runs before any Deliver).
- pr_provider: none at project level overrides a global gh/tea/auto -> no PR, push still happens for commit_push_pr.
- tea stdout without any URL -> PRURL empty, no error (same as gh with empty output).
- PR body with newlines/quotes passed as a single argv element to --description (no shell involved).
- Global delivery.pr_provider: auto is valid and applies to every project without its own pr_provider.

## CHANGE PLAN
### `@koda`
- `modify` `internal/config/config.go` — Add DeliveryConfig.GiteaHosts/GHBinary/TeaBinary and ProjectConfig.PRProvider (yaml tags, omitempty); widen delivery.pr_provider validation to gh|tea|auto|none; validate project pr_provider in ProjectsFile.Validate; add ProjectConfig.EffectivePRProvider and DeliveryConfig.PRBinary helpers.
- `modify` `internal/config/config_test.go` — Table tests: valid/invalid global and per-project pr_provider values, EffectivePRProvider inheritance/override/default, PRBinary defaults and overrides, Clone preserves gitea_hosts and pr_provider.
- `create` `internal/gitops/prprovider.go` — OriginHost (git remote get-url origin + URL/scp-like host parsing), ResolvePRProvider (auto -> gh/tea/error) and CheckPRBinary (exec.LookPath with actionable error).
- `create` `internal/gitops/prprovider_test.go` — Table tests for host parsing (https, http with port, ssh://, scp-like, git://, userinfo), ResolvePRProvider for github.com/gitea_hosts match/unknown host/no origin/explicit providers using temp git repos (core.autocrlf=false), CheckPRBinary found/not found.
- `modify` `internal/gitops/delivery.go` — Add DeliverRequest.TeaBinary; validate PRProvider and run CheckPRBinary before staging when strategy is commit_push_pr; dispatch to createPullRequestGH or new createPullRequestTea (tea pr create --head/--title/--description/--base, WIP: prefix for draft, URL extraction from stdout).
- `modify` `internal/gitops/gitops_test.go` — Mirror the fake gh test with a fake tea binary: assert argv (--head, --title with/without 'WIP: ', --description body, --base), parsed PR URL, and that a missing CLI binary fails before any commit is created.
- `modify` `internal/orchestrator/fsm.go` — In the delivery phase, for commit_push_pr resolve provider + binary for every project before the delivery loop (fail fast, EventLog with resolved provider), then pass resolved PRProvider, GHBinary (deps override else config) and TeaBinary to gitops.DeliverRequest.
- `modify` `templates/config.yaml` — Document delivery.pr_provider gh|tea|auto|none, gitea_hosts list and optional gh_binary/tea_binary (including the SSH alias note).
- `modify` `templates/projects.yaml` — Add a commented per-project pr_provider example (auto|gh|tea|none, overrides delivery.pr_provider).
- **Verification:** `gofmt -l internal/config internal/gitops internal/orchestrator`, `go vet ./...`, `go test -race -count=1 ./internal/config/... ./internal/gitops/... ./internal/orchestrator/...`, `go test -race ./...`, `go build ./cmd/bitrail`

## RISKS
- tea output format varies by version; URL extraction is heuristic (last http(s) token), so an empty pr_url is possible but not an error.
- tea infers the target repo/login from the working directory's remote; with multiple tea logins for the same host it may pick the wrong one (user must configure `tea login default`).
- `tea pr create --base` and `--head` flag names must match the installed tea; older versions may differ, and the configurable tea_binary does not cover flag changes.
- Self-hosted GitHub Enterprise under auto errors unless pr_provider: gh is set explicitly; this is intentional to avoid guessing.
- exec.LookPath on Windows resolves extensions (gh.exe); fake-binary tests must build an executable per OS, following the existing fake gh pattern.
- Fail-fast resolution in the orchestrator duplicates the check inside Deliver (defense in depth); both must stay consistent.

## DONE WHEN
- Existing configs (global pr_provider gh, no project field) pass validation and deliver exactly as before (existing gitops/tui dogfood tests green).
- Project with pr_provider: tea creates the PR via the configured tea binary; pr_draft: true prefixes the title with 'WIP: '; pr_url is parsed from tea output (fake binary test).
- pr_provider: auto resolves gh for github.com origins and tea for hosts listed in delivery.gitea_hosts; unknown hosts return the documented error (unit tests).
- A missing gh/tea binary for commit_push_pr fails before any commit or push, with an error naming delivery.<provider>_binary (test).
- Invalid pr_provider values in config.yaml or projects.yaml are rejected by validation (tests).
- go vet ./..., go test -race ./... and go build ./cmd/bitrail all pass.

---

## AS-BUILT RECONCILIATION (`2026-11-30_02-tem-projetos-que-usam-o-github-por-m-h-p` — `@koda`)

### Deviations from Plan
- None

### Verified Contracts
- config.DeliveryConfig: pr_provider (auto|gh|tea|none), gitea_hosts, gh_binary e tea_binary com defaults e validação
- config.Project.PRProvider sobrescreve delivery.pr_provider por projeto
- gitops.ResolvePRProvider resolve modo auto localmente via git remote get-url origin (github.com -> gh, host em gitea_hosts -> tea, demais -> erro) sem sonda de rede
- gitops.Deliver suporta criação de PR via gh e tea (prefixo WIP: quando pr_draft=true)
- orchestrator valida provider e CLI via exec.LookPath em todos os projetos antes do primeiro commit em commit_push_pr

