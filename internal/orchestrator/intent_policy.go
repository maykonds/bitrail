package orchestrator

import (
	"fmt"
	"strings"

	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/store"
	"bitrail/templates"
)

// LegacyFastMaxChangedFiles is the strict cap on changed files when --allow-legacy-fast
// permits FAST execution on a legacy project before promoting to Blind Critic.
const LegacyFastMaxChangedFiles = 2

// EffectivePolicy is the deterministic authorization and execution policy computed by Go
// from the human request, project rules (including maturity: legacy), and advisory IntentIR.
// An LLM recommendation in IntentIR can promote rigor upward, but can NEVER widen
// read-only authorization, downgrade a stricter requested profile, or bypass legacy policy.
type EffectivePolicy struct {
	RequestedProfile   string   `json:"requested_profile"`
	RecommendedProfile string   `json:"recommended_profile,omitempty"`
	EffectiveProfile   string   `json:"effective_profile"`
	AuthorizedReadOnly bool     `json:"authorized_read_only"`
	LegacyMode         bool     `json:"legacy_mode,omitempty"`
	LegacyProjects     []string `json:"legacy_projects,omitempty"`
	AllowLegacyFast    bool     `json:"allow_legacy_fast,omitempty"`
	Promoted           bool     `json:"promoted,omitempty"`
	PromotionReason    string   `json:"promotion_reason,omitempty"`
	DowngradeBlocked   bool     `json:"downgrade_blocked,omitempty"`
	DowngradeReason    string   `json:"downgrade_reason,omitempty"`
}

// NormalizeIntentDirect deterministically builds a DIRECT IntentIR (0 LLM tokens),
// preserving OriginalRequest verbatim with user_reported provenance.
func NormalizeIntentDirect(prompt string, projects []string, requestedProfile string) *contracts.IntentIR {
	clean := strings.TrimSpace(prompt)
	prof, err := store.NormalizeProfile(requestedProfile)
	if err != nil {
		prof = store.ProfileStandard
	}
	readOnly := prof == store.ProfileInspect
	maxPhase := "deliver"
	if readOnly {
		maxPhase = "inspect"
	}
	return &contracts.IntentIR{
		SchemaVersion:   1,
		CompilationMode: contracts.IntentModeDirect,
		OriginalRequest: clean,
		Objective:       clean,
		KnownFacts: []contracts.ProvenancedFact{
			{Statement: clean, Provenance: contracts.ProvenanceUserReported},
		},
		RecommendedScope: contracts.ScopeRecommendation{
			ReadOnly: readOnly,
			MaxPhase: maxPhase,
		},
		RecommendedProfile: prof,
	}
}

// ResolveEffectivePolicy deterministically reconciles the human-requested profile with
// IntentIR recommendations, repository scope, and project maturity (M25: maturity: legacy).
// Legacy policy is resolved exclusively in Go from projects.yaml and can never be downgraded
// by prompt wording, --profile fast, or IntentIR recommendations unless explicitly opted in
// via ResolveEffectivePolicyWithOptions(..., allowLegacyFast=true).
func ResolveEffectivePolicy(requestedProfile string, ir *contracts.IntentIR, projects []string, pfs ...*config.ProjectsFile) EffectivePolicy {
	var pf *config.ProjectsFile
	if len(pfs) > 0 {
		pf = pfs[0]
	}
	return ResolveEffectivePolicyWithOptions(requestedProfile, ir, projects, pf, false)
}

// ResolveEffectivePolicyWithOptions reconciles the requested profile with IntentIR, project
// maturity, and explicit opt-in flags (such as allowLegacyFast).
func ResolveEffectivePolicyWithOptions(requestedProfile string, ir *contracts.IntentIR, projects []string, pf *config.ProjectsFile, allowLegacyFast bool) EffectivePolicy {
	explicitReq := strings.TrimSpace(requestedProfile) != ""
	reqProf, err := store.NormalizeProfile(requestedProfile)
	if err != nil {
		reqProf = store.ProfileStandard
	}

	var legacyProjects []string
	if pf != nil {
		legacyProjects = pf.LegacyProjects(projects)
	}

	pol := EffectivePolicy{
		RequestedProfile: reqProf,
		EffectiveProfile: reqProf,
		LegacyMode:       len(legacyProjects) > 0,
		LegacyProjects:   legacyProjects,
	}

	var recProf string
	var recReadOnly bool
	if ir != nil {
		recProf = strings.ToLower(strings.TrimSpace(ir.RecommendedProfile))
		recReadOnly = ir.RecommendedScope.ReadOnly || recProf == store.ProfileInspect
		pol.RecommendedProfile = recProf
	}

	// Hard Invariant 1: read-only authorization requested by the human can NEVER be widened.
	if reqProf == store.ProfileInspect {
		pol.EffectiveProfile = store.ProfileInspect
		pol.AuthorizedReadOnly = true
		if recProf != "" && recProf != store.ProfileInspect {
			pol.DowngradeBlocked = true
			pol.DowngradeReason = fmt.Sprintf("read-only inspect profile cannot be widened to %q by IntentIR", recProf)
		}
		return pol
	}

	// If the human did not explicitly force a write profile and IntentIR recommends read-only,
	// honor the safer read-only recommendation (never weakens legacy write protections).
	if !explicitReq && recReadOnly {
		pol.EffectiveProfile = store.ProfileInspect
		pol.AuthorizedReadOnly = true
		return pol
	}

	// Hard Invariant 2 (M25): if ANY project in the demand has maturity: legacy, write runs
	// cannot run in FAST mode unless explicitly opted in via --allow-legacy-fast (which keeps
	// FAST capped at LegacyFastMaxChangedFiles before promoting to Blind Critic).
	if pol.LegacyMode && pol.EffectiveProfile == store.ProfileFast {
		if allowLegacyFast {
			pol.AllowLegacyFast = true
		} else {
			pol.EffectiveProfile = store.ProfileStandard
			pol.Promoted = true
			reason := fmt.Sprintf("legacy policy (@%s): promoted from fast to standard; legacy safeguards cannot be bypassed", strings.Join(legacyProjects, ", @"))
			pol.PromotionReason = reason
			pol.DowngradeBlocked = true
			pol.DowngradeReason = reason
		}
	}

	// Multi-project FAST demands are always promoted to STANDARD.
	if pol.EffectiveProfile == store.ProfileFast && len(projects) > 1 {
		pol.EffectiveProfile = store.ProfileStandard
		pol.Promoted = true
		pol.PromotionReason = fmt.Sprintf("multi-project demand (%d projects) promoted from fast to standard", len(projects))
	}

	// Compare write profile strictness ranks: fast(1) < standard(2) < strict(3).
	if recRank := writeProfileRank(recProf); recRank > 0 {
		effRank := writeProfileRank(pol.EffectiveProfile)
		switch {
		case recRank > effRank:
			prev := pol.EffectiveProfile
			pol.EffectiveProfile = recProf
			pol.Promoted = true
			pol.PromotionReason = fmt.Sprintf("promoted from %s to %s per IntentIR risk recommendation", prev, recProf)
		case recRank < effRank:
			pol.DowngradeBlocked = true
			pol.DowngradeReason = fmt.Sprintf("blocked downgrade from %s to %s", pol.EffectiveProfile, recProf)
		}
	}

	return pol
}

func writeProfileRank(p string) int {
	switch p {
	case store.ProfileFast:
		return 1
	case store.ProfileStandard:
		return 2
	case store.ProfileStrict:
		return 3
	default:
		return 0
	}
}

func buildIntentIRPrompt(skillMD, mode, originalRequest, contextMD string) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(skillMD))
	fmt.Fprintf(&b, "\n\n---\n\n# COMPILATION MODE: `%s`\n", mode)
	if mode == contracts.IntentModeDeep {
		b.WriteString("Perform thorough analysis: decompose investigation fronts, map alternatives, risks, and verification criteria.\n")
	}
	b.WriteString("\n# ORIGINAL USER REQUEST\n\n")
	b.WriteString(strings.TrimSpace(originalRequest))
	b.WriteString("\n\n---\n\n# 01-context.md\n\n")
	b.WriteString(strings.TrimSpace(contextMD))
	fmt.Fprintf(&b, "\n\nReturn ONLY a valid IntentIR JSON object (schema_version=1, compilation_mode=%q, original_request preserved verbatim) wrapped in <<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>.\n", mode)
	return b.String()
}

func readEmbeddedIntentSkill() string {
	raw, err := templates.FS.ReadFile("skills/intent/intent-compiler.md")
	if err != nil {
		return ""
	}
	return string(raw)
}
