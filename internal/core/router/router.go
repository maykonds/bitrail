package router

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"bitrail/internal/core/repo"
)

// Lane enumerates the 4 canonical execution lanes from RF-02.
type Lane string

const (
	LaneInspect Lane = "inspect"
	LaneFast    Lane = "fast"
	LanePlan    Lane = "plan"
	LaneCross   Lane = "cross"
)

// LogicalRole represents the 5 logical model routing slots from RF-02.
type LogicalRole string

const (
	RoleTriage    LogicalRole = "triage"
	RoleArchitect LogicalRole = "architect"
	RoleExecutor  LogicalRole = "executor"
	RoleCritic    LogicalRole = "critic"
	RoleLibrarian LogicalRole = "librarian"
)

// TargetProject binds a resolved @alias to its disk path and repo config.
type TargetProject struct {
	Alias  string
	Path   string
	Config *repo.RepoConfig
}

// ExecutionPlan is the deterministic plan produced by Pre-Flight Triage before dispatch.
type ExecutionPlan struct {
	Lane            Lane                   `json:"lane"`
	Overridden      bool                   `json:"overridden,omitempty"`
	ReadOnly        bool                   `json:"read_only"`
	UseWorktree     bool                   `json:"use_worktree"`
	LegacyImpactMap bool                   `json:"legacy_impact_map"`
	BlindCritic     bool                   `json:"blind_critic"`
	GatesEnabled    bool                   `json:"gates_enabled"`
	MemorySync      bool                   `json:"memory_sync"`
	SharedContract  bool                   `json:"shared_contract,omitempty"`
	RoleTiers       map[LogicalRole]string `json:"role_tiers"`
	Reasons         []string               `json:"reasons"`
	MatchedCritical []string               `json:"matched_critical,omitempty"`
}

// Override allows 1-key user overrides from the Cockpit TUI without typing flags in the prompt.
type Override struct {
	Lane        Lane
	BlindCritic *bool
	MemorySync  *bool
	Gates       *bool
}

// TriageRequest is the input to the zero-token Pre-Flight Policy Router.
type TriageRequest struct {
	Prompt   string
	Projects []TargetProject
}

var (
	inspectLeadRe = regexp.MustCompile(`(?i)^\s*(por\s+que|porque|como\s+funciona|onde\s+fica|o\s+que\s+(faz|é)|explique|explica|analise|analisa|audite|audita|investigue|investiga|mapeie|mapeia|liste|lista|verifique|verifica|qual\s+|quais\s+|why\s+|how\s+does|where\s+is|what\s+does|explain|audit|inspect|analyze|investigate|trace|review\s+only|read[\s-]?only)\b`)
	writeVerbRe   = regexp.MustCompile(`(?i)\b(implemente|implementa|implement|crie|cria|create|adicione|adiciona|add|corrija|corrige|fix|refatore|refatora|refactor|altere|altera|change|atualize|atualiza|update|remova|remove|delete|migre|migra|migrate|escreva|escreve|write|edite|edita|edit)\b`)
	planSignalRe  = regexp.MustCompile(`(?i)\b(refator|refactor|migra|migrat|arquitet|architect|redesign|reescrev|rewrite|feature|nova\s+funcionalidade|novo\s+m[oó]dulo|new\s+module|autentica|auth|pagament|payment|billing|banco\s+de\s+dados|schema|concorr[eê]ncia|concurrency|multi[\s-]?repo|contrato|contract)\b`)
	tokenPathRe   = regexp.MustCompile(`[A-Za-z0-9_.\-/]+/[A-Za-z0-9_.\-/]+`)
)

// Plan executes deterministic zero-token Pre-Flight Triage (RF-02) to infer the ExecutionPlan.
// It never performs blocking network/LLM calls by default (preventing ADR-201 wrapper tax).
func Plan(req TriageRequest) *ExecutionPlan {
	cleanPrompt := stripMentions(req.Prompt)
	plan := &ExecutionPlan{
		RoleTiers: defaultRoleTiers(),
	}

	var anyLegacy bool
	var anyGates bool
	var anyMemSync bool
	var criticalHits []string
	var defaultLaneCfg string
	criticMode := "auto"

	for _, tp := range req.Projects {
		if tp.Config == nil {
			continue
		}
		mergeRoleTiers(plan.RoleTiers, tp.Config.Routing.Models)
		if tp.Config.Project.Legacy {
			anyLegacy = true
		}
		if len(tp.Config.Gates.Commands) > 0 {
			anyGates = true
		}
		if tp.Config.Memory.AutoSyncOnFinish {
			anyMemSync = true
		}
		if dl := strings.ToLower(strings.TrimSpace(tp.Config.Routing.DefaultLane)); dl != "" && dl != "auto" && defaultLaneCfg == "" {
			defaultLaneCfg = dl
		}
		if cm := strings.ToLower(strings.TrimSpace(tp.Config.Routing.BlindCritic.Mode)); cm == "always" {
			criticMode = "always"
		} else if cm == "off" && criticMode != "always" {
			criticMode = "off"
		}
		for _, hit := range matchCriticalPaths(cleanPrompt, tp.Config.Project.CriticalPaths) {
			criticalHits = append(criticalHits, fmt.Sprintf("%s:%s", tp.Alias, hit))
		}
	}
	plan.MatchedCritical = criticalHits

	// 1. Lane detection (deterministic rules ordered by safety & scope)
	switch {
	case len(req.Projects) >= 2:
		plan.Lane = LaneCross
		plan.SharedContract = true
		plan.Reasons = append(plan.Reasons, fmt.Sprintf("%d @projects referenced -> cross lane with shared contract", len(req.Projects)))

	case isReadOnlyIntent(cleanPrompt):
		plan.Lane = LaneInspect
		plan.ReadOnly = true
		plan.Reasons = append(plan.Reasons, "read-only inquiry/audit intent detected")

	case defaultLaneCfg != "":
		plan.Lane = Lane(defaultLaneCfg)
		plan.ReadOnly = plan.Lane == LaneInspect
		plan.Reasons = append(plan.Reasons, fmt.Sprintf("repo default_lane=%s", defaultLaneCfg))

	case anyLegacy:
		plan.Lane = LanePlan
		plan.Reasons = append(plan.Reasons, "target project marked legacy:true -> promoted to plan")

	case len(criticalHits) > 0:
		plan.Lane = LanePlan
		plan.Reasons = append(plan.Reasons, fmt.Sprintf("touches critical_paths (%s)", strings.Join(criticalHits, ", ")))

	case planSignalRe.MatchString(cleanPrompt) || len(cleanPrompt) > 260:
		plan.Lane = LanePlan
		plan.Reasons = append(plan.Reasons, "architectural/feature/refactor scope detected")

	default:
		plan.Lane = LaneFast
		plan.Reasons = append(plan.Reasons, "narrow single-repo change -> fast lane")
	}

	// 2. Skills, Guardrails & Worktree derivation
	if plan.ReadOnly {
		plan.UseWorktree = false
		plan.LegacyImpactMap = anyLegacy
		plan.BlindCritic = false
		plan.GatesEnabled = false
		plan.MemorySync = false
		return plan
	}

	plan.UseWorktree = true
	plan.GatesEnabled = anyGates
	plan.MemorySync = anyMemSync || len(req.Projects) == 0

	if anyLegacy {
		plan.LegacyImpactMap = true
		plan.Reasons = append(plan.Reasons, "legacy-impact-map enabled automatically")
	}

	switch criticMode {
	case "always":
		plan.BlindCritic = true
		plan.Reasons = append(plan.Reasons, "blind_critic.mode=always")
	case "off":
		plan.BlindCritic = false
	default: // auto
		if plan.Lane == LanePlan || plan.Lane == LaneCross || len(criticalHits) > 0 || anyLegacy {
			plan.BlindCritic = true
			plan.Reasons = append(plan.Reasons, "blind-critic auto-enabled for complex/critical scope")
		}
	}

	return plan
}

// ApplyOverride mutates a cloned ExecutionPlan with explicit 1-key user overrides.
func (p *ExecutionPlan) ApplyOverride(ov Override) *ExecutionPlan {
	cp := *p
	cp.RoleTiers = make(map[LogicalRole]string, len(p.RoleTiers))
	for k, v := range p.RoleTiers {
		cp.RoleTiers[k] = v
	}
	cp.Reasons = append([]string(nil), p.Reasons...)
	cp.Overridden = true

	if ov.Lane != "" {
		cp.Lane = ov.Lane
		cp.ReadOnly = ov.Lane == LaneInspect
		cp.UseWorktree = !cp.ReadOnly
		cp.SharedContract = ov.Lane == LaneCross
		if cp.ReadOnly {
			cp.BlindCritic = false
			cp.GatesEnabled = false
			cp.MemorySync = false
		}
		cp.Reasons = append(cp.Reasons, fmt.Sprintf("user override lane=%s", ov.Lane))
	}
	if ov.BlindCritic != nil && !cp.ReadOnly {
		cp.BlindCritic = *ov.BlindCritic
		cp.Reasons = append(cp.Reasons, fmt.Sprintf("user override blind-critic=%v", *ov.BlindCritic))
	}
	if ov.MemorySync != nil && !cp.ReadOnly {
		cp.MemorySync = *ov.MemorySync
		cp.Reasons = append(cp.Reasons, fmt.Sprintf("user override mem-sync=%v", *ov.MemorySync))
	}
	if ov.Gates != nil && !cp.ReadOnly {
		cp.GatesEnabled = *ov.Gates
		cp.Reasons = append(cp.Reasons, fmt.Sprintf("user override gates=%v", *ov.Gates))
	}
	return &cp
}

// FormatOneLine renders the RF-02 Section 3.4 transparent 1-line plan summary.
// Example: [auto: plan | legacy-map + blind-critic + gates + mem-sync | worktree]
func (p *ExecutionPlan) FormatOneLine() string {
	prefix := "auto"
	if p.Overridden {
		prefix = "override"
	}
	var features []string
	if p.SharedContract {
		features = append(features, "shared-contract")
	}
	if p.LegacyImpactMap {
		features = append(features, "legacy-map")
	}
	if p.BlindCritic {
		features = append(features, "blind-critic")
	}
	if p.GatesEnabled {
		features = append(features, "gates")
	}
	if p.MemorySync {
		features = append(features, "mem-sync")
	}
	featStr := "direct"
	if len(features) > 0 {
		featStr = strings.Join(features, " + ")
	}
	isoStr := "read-only"
	if p.UseWorktree {
		isoStr = "worktree"
	}
	return fmt.Sprintf("[%s: %s | %s | %s]", prefix, p.Lane, featStr, isoStr)
}

func isReadOnlyIntent(cleanPrompt string) bool {
	if cleanPrompt == "" {
		return false
	}
	hasWrite := writeVerbRe.MatchString(cleanPrompt)
	if hasWrite {
		return false
	}
	if inspectLeadRe.MatchString(cleanPrompt) {
		return true
	}
	if strings.HasSuffix(strings.TrimSpace(cleanPrompt), "?") {
		return true
	}
	return false
}

func stripMentions(prompt string) string {
	fields := strings.Fields(prompt)
	var kept []string
	for _, f := range fields {
		if strings.HasPrefix(f, "@") && len(f) > 1 {
			continue
		}
		kept = append(kept, f)
	}
	return strings.TrimSpace(strings.Join(kept, " "))
}

func matchCriticalPaths(prompt string, criticalGlobs []string) []string {
	if len(criticalGlobs) == 0 || prompt == "" {
		return nil
	}
	lowPrompt := strings.ToLower(prompt)
	pathTokens := tokenPathRe.FindAllString(prompt, -1)
	var hits []string
	seen := make(map[string]bool)

	for _, g := range criticalGlobs {
		norm := strings.ToLower(strings.TrimPrefix(filepathSlash(g), "./"))
		if norm == "" {
			continue
		}
		prefix := strings.TrimSuffix(strings.TrimSuffix(norm, "/**"), "/*")
		matched := false
		if prefix != "" && strings.Contains(lowPrompt, prefix) {
			matched = true
		}
		if !matched {
			for _, tok := range pathTokens {
				lt := strings.ToLower(strings.TrimPrefix(filepathSlash(tok), "./"))
				if matchGlob(lt, norm) {
					matched = true
					break
				}
			}
		}
		if matched && !seen[g] {
			seen[g] = true
			hits = append(hits, g)
		}
	}
	return hits
}

func matchGlob(target, pattern string) bool {
	if strings.HasSuffix(pattern, "/**") {
		base := strings.TrimSuffix(pattern, "/**")
		return target == base || strings.HasPrefix(target, base+"/")
	}
	ok, err := path.Match(pattern, target)
	return err == nil && ok
}

func filepathSlash(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), "\\", "/")
}

func defaultRoleTiers() map[LogicalRole]string {
	return map[LogicalRole]string{
		RoleTriage:    "fast",
		RoleArchitect: "strong",
		RoleExecutor:  "balanced",
		RoleCritic:    "strong",
		RoleLibrarian: "fast",
	}
}

func mergeRoleTiers(dst map[LogicalRole]string, m repo.RoleModelMap) {
	if strings.TrimSpace(m.Triage) != "" {
		dst[RoleTriage] = strings.TrimSpace(m.Triage)
	}
	if strings.TrimSpace(m.Architect) != "" {
		dst[RoleArchitect] = strings.TrimSpace(m.Architect)
	}
	if strings.TrimSpace(m.Executor) != "" {
		dst[RoleExecutor] = strings.TrimSpace(m.Executor)
	}
	if strings.TrimSpace(m.Critic) != "" {
		dst[RoleCritic] = strings.TrimSpace(m.Critic)
	}
	if strings.TrimSpace(m.Librarian) != "" {
		dst[RoleLibrarian] = strings.TrimSpace(m.Librarian)
	}
}
