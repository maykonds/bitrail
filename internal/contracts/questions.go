package contracts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

const MaxDiscoveryQuestions = 5

// Assumption confidence levels in Contract B v2.
const (
	ConfidenceHigh   = "high"
	ConfidenceMedium = "medium"
	ConfidenceLow    = "low"
)

// QuestionsReport is Contract B (03-questions.json), supporting v1 and v2 (backward-compatible).
type QuestionsReport struct {
	SchemaVersion       int                 `json:"schema_version"`
	RunID               string              `json:"run_id"`
	Status              string              `json:"status"`
	AffectedProjects    []string            `json:"affected_projects"`
	DiscoveredFiles     []DiscoveredFile    `json:"discovered_files"`
	ReferencedPastSpecs []string            `json:"referenced_past_specs"`
	ImpactMap           *DiscoveryImpactMap `json:"impact_map,omitempty"`
	Assumptions         []Assumption        `json:"assumptions"`
	Questions           []Question          `json:"questions"`
}

// DiscoveryImpactMap captures technical impact and remaining unknowns discovered in Phase 2 (M25).
type DiscoveryImpactMap struct {
	EntryPoints      []string `json:"entry_points,omitempty"`
	Callers          []string `json:"callers,omitempty"`
	DataWrites       []string `json:"data_writes,omitempty"`
	SideEffects      []string `json:"side_effects,omitempty"`
	ContractsTouched []string `json:"contracts_touched,omitempty"`
	Unknowns         []string `json:"unknowns,omitempty"`
}

// RemainingUnknowns returns non-empty trimmed unknowns still unresolved after a discovery round.
func (m *DiscoveryImpactMap) RemainingUnknowns() []string {
	if m == nil {
		return nil
	}
	var out []string
	for _, u := range m.Unknowns {
		if t := strings.TrimSpace(u); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// Assumption represents a technical assumption made during Discovery (Contract B v2).
// UnmarshalJSON accepts both v2 objects {id, text, confidence, evidence} and v1 strings.
type Assumption struct {
	ID         string `json:"id"`
	Text       string `json:"text"`
	Confidence string `json:"confidence"` // high | medium | low
	Evidence   string `json:"evidence,omitempty"`
}

// UnmarshalJSON decodes either a legacy JSON string or a v2 Assumption object.
func (a *Assumption) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return fmt.Errorf("empty assumption")
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*a = Assumption{
			Text:       strings.TrimSpace(s),
			Confidence: ConfidenceHigh,
		}
		return nil
	}
	type rawAssumption Assumption
	var raw rawAssumption
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	*a = Assumption(raw)
	return nil
}

// DiscoveredFile maps a discovered file in a project to its role.
type DiscoveredFile struct {
	Project string `json:"project"`
	Path    string `json:"path"`
	Role    string `json:"role"`
}

// Question represents a single clarifying question for the human operator.
type Question struct {
	ID           string   `json:"id"`
	Project      string   `json:"project"`
	Topic        string   `json:"topic"`
	AssumptionID string   `json:"assumption_id,omitempty"`
	Question     string   `json:"question"`
	WhyItMatters string   `json:"why_it_matters"`
	Type         string   `json:"type"`
	Options      []string `json:"options"`
	Default      string   `json:"default"`
	Required     bool     `json:"required"`
}

// UncoveredLowAssumptions returns assumptions with confidence=="low" that do not have a
// corresponding clarifying question in q.Questions.
func (q *QuestionsReport) UncoveredLowAssumptions() []Assumption {
	if q == nil {
		return nil
	}
	var out []Assumption
	for _, a := range q.Assumptions {
		if !strings.EqualFold(strings.TrimSpace(a.Confidence), ConfidenceLow) {
			continue
		}
		if !q.hasQuestionForAssumption(a) {
			out = append(out, a)
		}
	}
	return out
}

func (q *QuestionsReport) hasQuestionForAssumption(a Assumption) bool {
	aid := strings.TrimSpace(a.ID)
	for _, qu := range q.Questions {
		if aid != "" {
			if strings.EqualFold(strings.TrimSpace(qu.AssumptionID), aid) || strings.EqualFold(strings.TrimSpace(qu.ID), aid) {
				return true
			}
			if containsTokenCI(qu.Topic+" "+qu.Question+" "+qu.WhyItMatters, aid) {
				return true
			}
		}
	}
	return false
}

func containsTokenCI(haystack, token string) bool {
	if token == "" {
		return false
	}
	lowerH := strings.ToLower(haystack)
	lowerT := strings.ToLower(token)
	off := 0
	for {
		idx := strings.Index(lowerH[off:], lowerT)
		if idx < 0 {
			return false
		}
		pos := off + idx
		end := pos + len(lowerT)
		beforeOK := pos == 0 || !isIdentRune(rune(lowerH[pos-1]))
		afterOK := end == len(lowerH) || !isIdentRune(rune(lowerH[end]))
		if beforeOK && afterOK {
			return true
		}
		off = pos + 1
	}
}

func isIdentRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

// Validate enforces Contract B (v1/v2) invariants and deterministically forces
// status="needs_clarification" when any low-confidence assumption lacks a corresponding question.
func (q *QuestionsReport) Validate() error {
	if q.SchemaVersion != 1 && q.SchemaVersion != 2 {
		return fmt.Errorf("schema_version must be 1 or 2, got %d", q.SchemaVersion)
	}
	if strings.TrimSpace(q.RunID) == "" {
		return fmt.Errorf("run_id is required")
	}
	if len(q.Questions) > MaxDiscoveryQuestions {
		return fmt.Errorf("questions count %d exceeds maximum of %d", len(q.Questions), MaxDiscoveryQuestions)
	}

	seenAssumptions := make(map[string]struct{}, len(q.Assumptions))
	for i := range q.Assumptions {
		a := &q.Assumptions[i]
		a.Text = strings.TrimSpace(a.Text)
		if a.Text == "" {
			return fmt.Errorf("assumptions[%d]: text is required", i)
		}
		conf := strings.ToLower(strings.TrimSpace(a.Confidence))
		if conf == "" {
			conf = ConfidenceMedium
		}
		switch conf {
		case ConfidenceHigh, ConfidenceMedium, ConfidenceLow:
			a.Confidence = conf
		default:
			return fmt.Errorf("assumptions[%d]: invalid confidence %q (expected high, medium, or low)", i, a.Confidence)
		}
		id := strings.TrimSpace(a.ID)
		if id == "" {
			for n := i + 1; ; n++ {
				cand := fmt.Sprintf("A%d", n)
				if _, exists := seenAssumptions[cand]; !exists {
					id = cand
					break
				}
			}
		}
		if _, dup := seenAssumptions[id]; dup {
			return fmt.Errorf("assumptions[%d]: duplicate id %q", i, id)
		}
		seenAssumptions[id] = struct{}{}
		a.ID = id
	}

	seenIDs := make(map[string]struct{}, len(q.Questions))
	for i, item := range q.Questions {
		if strings.TrimSpace(item.ID) == "" {
			return fmt.Errorf("questions[%d]: id is required", i)
		}
		if _, dup := seenIDs[item.ID]; dup {
			return fmt.Errorf("questions[%d]: duplicate id %q", i, item.ID)
		}
		seenIDs[item.ID] = struct{}{}

		if strings.TrimSpace(item.Question) == "" {
			return fmt.Errorf("questions[%d] (%s): question text is required", i, item.ID)
		}
		if strings.TrimSpace(item.WhyItMatters) == "" {
			return fmt.Errorf("questions[%d] (%s): why_it_matters is required", i, item.ID)
		}
		switch item.Type {
		case "single_choice", "multi_choice":
			if len(item.Options) < 2 {
				return fmt.Errorf("questions[%d] (%s): type %q requires at least 2 options", i, item.ID, item.Type)
			}
		case "free_text":
		default:
			return fmt.Errorf("questions[%d] (%s): invalid type %q", i, item.ID, item.Type)
		}
	}

	switch q.Status {
	case "ready_for_spec":
		if len(q.Questions) != 0 {
			return fmt.Errorf("status ready_for_spec requires 0 questions, got %d", len(q.Questions))
		}
	case "needs_clarification":
	default:
		return fmt.Errorf("invalid status %q: expected 'needs_clarification' or 'ready_for_spec'", q.Status)
	}

	// Deterministic M25 invariant: any low-confidence assumption without a corresponding
	// question forces status="needs_clarification" so the human reviews it before Spec.
	uncoveredLow := q.UncoveredLowAssumptions()
	if len(uncoveredLow) > 0 {
		q.Status = "needs_clarification"
	}

	if q.Status == "needs_clarification" && len(q.Questions) == 0 && len(uncoveredLow) == 0 {
		return fmt.Errorf("status needs_clarification requires at least 1 question")
	}

	return nil
}

// AnswersReport is Contract B (04-answers.json).
type AnswersReport struct {
	SchemaVersion       int                  `json:"schema_version"`
	RunID               string               `json:"run_id"`
	AnsweredAt          string               `json:"answered_at"`
	Answers             []Answer             `json:"answers"`
	AssumptionDecisions []AssumptionDecision `json:"assumption_decisions,omitempty"`
	AddedProjects       []string             `json:"added_projects"`
	ExtraConstraints    []string             `json:"extra_constraints"`
}

// AssumptionDecision records whether the human confirmed or rejected a Discovery assumption (M25).
type AssumptionDecision struct {
	AssumptionID string `json:"assumption_id"`
	Text         string `json:"text,omitempty"`
	Confirmed    bool   `json:"confirmed"`
	Note         string `json:"note,omitempty"`
}

// Answer stores the human's response to a single question.
type Answer struct {
	QuestionID      string   `json:"question_id"`
	SelectedOptions []string `json:"selected_options"`
	CustomNote      string   `json:"custom_note"`
}

// FalseAssumptions returns all assumptions explicitly rejected by the human operator.
func (a *AnswersReport) FalseAssumptions(qr *QuestionsReport) []Assumption {
	if a == nil || len(a.AssumptionDecisions) == 0 {
		return nil
	}
	byID := make(map[string]Assumption)
	if qr != nil {
		for _, as := range qr.Assumptions {
			byID[as.ID] = as
		}
	}
	var out []Assumption
	for _, dec := range a.AssumptionDecisions {
		if dec.Confirmed {
			continue
		}
		if orig, ok := byID[dec.AssumptionID]; ok {
			if strings.TrimSpace(dec.Text) != "" {
				orig.Text = strings.TrimSpace(dec.Text)
			}
			out = append(out, orig)
			continue
		}
		out = append(out, Assumption{
			ID:         dec.AssumptionID,
			Text:       strings.TrimSpace(dec.Text),
			Confidence: ConfidenceLow,
		})
	}
	return out
}

// Validate enforces AnswersReport invariants.
func (a *AnswersReport) Validate() error {
	if a.SchemaVersion != 1 && a.SchemaVersion != 2 {
		return fmt.Errorf("schema_version must be 1 or 2, got %d", a.SchemaVersion)
	}
	if strings.TrimSpace(a.RunID) == "" {
		return fmt.Errorf("run_id is required")
	}
	for i, ans := range a.Answers {
		if strings.TrimSpace(ans.QuestionID) == "" {
			return fmt.Errorf("answers[%d]: question_id is required", i)
		}
	}
	for i, dec := range a.AssumptionDecisions {
		if strings.TrimSpace(dec.AssumptionID) == "" {
			return fmt.Errorf("assumption_decisions[%d]: assumption_id is required", i)
		}
	}
	return nil
}
