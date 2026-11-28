package contracts

import (
	"fmt"
	"strings"
)

const MaxDiscoveryQuestions = 5

// QuestionsReport is Contract B (03-questions.json).
type QuestionsReport struct {
	SchemaVersion       int              `json:"schema_version"`
	RunID               string           `json:"run_id"`
	Status              string           `json:"status"`
	AffectedProjects    []string         `json:"affected_projects"`
	DiscoveredFiles     []DiscoveredFile `json:"discovered_files"`
	ReferencedPastSpecs []string         `json:"referenced_past_specs"`
	Assumptions         []string         `json:"assumptions"`
	Questions           []Question       `json:"questions"`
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
	Question     string   `json:"question"`
	WhyItMatters string   `json:"why_it_matters"`
	Type         string   `json:"type"`
	Options      []string `json:"options"`
	Default      string   `json:"default"`
	Required     bool     `json:"required"`
}

// Validate enforces Contract B invariants.
func (q *QuestionsReport) Validate() error {
	if q.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", q.SchemaVersion)
	}
	if strings.TrimSpace(q.RunID) == "" {
		return fmt.Errorf("run_id is required")
	}
	if len(q.Questions) > MaxDiscoveryQuestions {
		return fmt.Errorf("questions count %d exceeds maximum of %d", len(q.Questions), MaxDiscoveryQuestions)
	}

	switch q.Status {
	case "ready_for_spec":
		if len(q.Questions) != 0 {
			return fmt.Errorf("status ready_for_spec requires 0 questions, got %d", len(q.Questions))
		}
	case "needs_clarification":
		if len(q.Questions) == 0 {
			return fmt.Errorf("status needs_clarification requires at least 1 question")
		}
	default:
		return fmt.Errorf("invalid status %q: expected 'needs_clarification' or 'ready_for_spec'", q.Status)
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
	return nil
}

// AnswersReport is Contract B (04-answers.json).
type AnswersReport struct {
	SchemaVersion    int      `json:"schema_version"`
	RunID            string   `json:"run_id"`
	AnsweredAt       string   `json:"answered_at"`
	Answers          []Answer `json:"answers"`
	AddedProjects    []string `json:"added_projects"`
	ExtraConstraints []string `json:"extra_constraints"`
}

// Answer stores the human's response to a single question.
type Answer struct {
	QuestionID      string   `json:"question_id"`
	SelectedOptions []string `json:"selected_options"`
	CustomNote      string   `json:"custom_note"`
}

// Validate enforces AnswersReport invariants.
func (a *AnswersReport) Validate() error {
	if a.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", a.SchemaVersion)
	}
	if strings.TrimSpace(a.RunID) == "" {
		return fmt.Errorf("run_id is required")
	}
	for i, ans := range a.Answers {
		if strings.TrimSpace(ans.QuestionID) == "" {
			return fmt.Errorf("answers[%d]: question_id is required", i)
		}
	}
	return nil
}
