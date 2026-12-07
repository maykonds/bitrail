package contracts

import (
	"fmt"
	"strings"
)

// Intent compilation modes.
const (
	IntentModeDirect  = "direct"
	IntentModeCompile = "compile"
	IntentModeDeep    = "deep"
)

// Provenance labels for facts stored in IntentIR.
const (
	ProvenanceUserReported           = "user_reported"
	ProvenanceDeterministicPreflight = "deterministic_preflight"
	ProvenanceAgentDiscovered        = "agent_discovered"
)

// ProvenancedFact pairs a factual statement with its origin so reported facts are never
// conflated with verified technical diagnoses.
type ProvenancedFact struct {
	Statement  string `json:"statement"`
	Provenance string `json:"provenance"`
}

// ScopeRecommendation captures the compiler's advisory scope boundary.
// Effective authorization is always enforced by BitRail's deterministic Policy Engine in Go.
type ScopeRecommendation struct {
	ReadOnly bool   `json:"read_only"`
	MaxPhase string `json:"max_phase,omitempty"` // inspect | plan | execute | deliver
}

// IntentIR is the versioned semantic Intermediate Representation of a human demand
// (persisted as 00-intent.json when enabled). Recommendations in IntentIR never grant
// permissions or downgrade mandatory safety policies.
type IntentIR struct {
	SchemaVersion             int                 `json:"schema_version"`
	SkillVersion              string              `json:"skill_version,omitempty"`
	CompilationMode           string              `json:"compilation_mode"`
	OriginalRequest           string              `json:"original_request"`
	Objective                 string              `json:"objective"`
	Motivation                string              `json:"motivation,omitempty"`
	DemandTypes               []string            `json:"demand_types,omitempty"`
	KnownFacts                []ProvenancedFact   `json:"known_facts,omitempty"`
	Assumptions               []string            `json:"assumptions,omitempty"`
	Hypotheses                []string            `json:"hypotheses,omitempty"`
	Unknowns                  []string            `json:"unknowns,omitempty"`
	UserRequirements          []string            `json:"user_requirements,omitempty"`
	Preferences               []string            `json:"preferences,omitempty"`
	Constraints               []string            `json:"constraints,omitempty"`
	RecommendedScope          ScopeRecommendation `json:"recommended_scope,omitempty"`
	RecommendedProfile        string              `json:"recommended_profile,omitempty"`
	InvestigationRequirements []string            `json:"investigation_requirements,omitempty"`
	AcceptanceCriteria        []string            `json:"acceptance_criteria,omitempty"`
	Deliverables              []string            `json:"deliverables,omitempty"`
	BlockingQuestions         []string            `json:"blocking_questions,omitempty"`
}

// Validate enforces structural and provenance invariants on IntentIR.
func (ir *IntentIR) Validate() error {
	if ir.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", ir.SchemaVersion)
	}
	switch ir.CompilationMode {
	case IntentModeDirect, IntentModeCompile, IntentModeDeep:
	default:
		return fmt.Errorf("invalid compilation_mode %q: expected direct, compile, or deep", ir.CompilationMode)
	}
	if strings.TrimSpace(ir.OriginalRequest) == "" {
		return fmt.Errorf("original_request is required")
	}
	if strings.TrimSpace(ir.Objective) == "" {
		return fmt.Errorf("objective is required")
	}
	switch strings.ToLower(strings.TrimSpace(ir.RecommendedProfile)) {
	case "", "inspect", "fast", "standard", "strict":
	default:
		return fmt.Errorf("invalid recommended_profile %q", ir.RecommendedProfile)
	}
	for i, f := range ir.KnownFacts {
		if strings.TrimSpace(f.Statement) == "" {
			return fmt.Errorf("known_facts[%d]: statement is required", i)
		}
		switch f.Provenance {
		case ProvenanceUserReported, ProvenanceDeterministicPreflight, ProvenanceAgentDiscovered:
		default:
			return fmt.Errorf("known_facts[%d]: invalid provenance %q", i, f.Provenance)
		}
	}
	return nil
}

// ProjectForDiscovery returns a focused Markdown projection of IntentIR containing only
// the fields needed by Discovery (avoiding full JSON re-injection).
func (ir *IntentIR) ProjectForDiscovery() string {
	if ir == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Intent Projection (mode=%s)\n\n", ir.CompilationMode)
	fmt.Fprintf(&b, "- **Objective:** %s\n", strings.TrimSpace(ir.Objective))
	writeBulletSection(&b, "Hypotheses to Verify", ir.Hypotheses)
	writeBulletSection(&b, "Unknowns", ir.Unknowns)
	writeBulletSection(&b, "Investigation Requirements", ir.InvestigationRequirements)
	writeBulletSection(&b, "Constraints", ir.Constraints)
	writeBulletSection(&b, "User Requirements", ir.UserRequirements)
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// ProjectForSpec returns a focused Markdown projection of IntentIR for the Spec phase.
func (ir *IntentIR) ProjectForSpec() string {
	if ir == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Intent Projection (mode=%s)\n\n", ir.CompilationMode)
	fmt.Fprintf(&b, "- **Original Request:** %s\n", strings.TrimSpace(ir.OriginalRequest))
	fmt.Fprintf(&b, "- **Objective:** %s\n", strings.TrimSpace(ir.Objective))
	writeBulletSection(&b, "User Requirements", ir.UserRequirements)
	writeBulletSection(&b, "Constraints", ir.Constraints)
	writeBulletSection(&b, "Acceptance Criteria", ir.AcceptanceCriteria)
	writeBulletSection(&b, "Deliverables", ir.Deliverables)
	return strings.TrimRight(b.String(), "\n") + "\n"
}

func writeBulletSection(b *strings.Builder, title string, items []string) {
	var clean []string
	for _, it := range items {
		if t := strings.TrimSpace(it); t != "" {
			clean = append(clean, t)
		}
	}
	if len(clean) == 0 {
		return
	}
	fmt.Fprintf(b, "\n### %s\n", title)
	for _, it := range clean {
		fmt.Fprintf(b, "- %s\n", it)
	}
}
