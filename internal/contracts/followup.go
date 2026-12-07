package contracts

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// Follow-up base modes (00-followup.json, M23).
const (
	// FollowupUpdateBranch commits on top of the delivered branch (its PR updates in place).
	FollowupUpdateBranch = "update_branch"
	// FollowupNewBranch starts from the default branch because the delivered branch is merged.
	FollowupNewBranch = "new_branch"
)

// Delta item kinds (05-delta-spec.json, Contract G).
const (
	DeltaKindBug      = "bug"
	DeltaKindAdjust   = "adjust"
	DeltaKindNewScope = "new_scope"
)

// MaxTriageQuestions caps clarification questions of the triage phase.
const MaxTriageQuestions = 3

// FollowupBase is persisted as 00-followup.json: where each repository of the parent
// delivery resumes from. Resolved deterministically in Go (0 tokens).
type FollowupBase struct {
	SchemaVersion int            `json:"schema_version"`
	RunID         string         `json:"run_id"`
	ParentRunID   string         `json:"parent_run_id"`
	ChainRootID   string         `json:"chain_root_id"`
	Seq           int            `json:"seq"`
	Repos         []FollowupRepo `json:"repos"`
}

// FollowupRepo is the resolved base of one delivered repository.
type FollowupRepo struct {
	Project      string `json:"project"`
	Mode         string `json:"mode"` // update_branch | new_branch
	BaseSHA      string `json:"base_sha"`
	TargetBranch string `json:"target_branch"` // update_branch: delivered branch; new_branch: ""
	ParentBranch string `json:"parent_branch"`
	ParentPRURL  string `json:"parent_pr_url,omitempty"`
	Pushed       bool   `json:"pushed"`
	// LocalBranch: TargetBranch exists locally at BaseSHA (delivery verifies it did not move).
	LocalBranch bool `json:"local_branch,omitempty"`
	// DiffFrom..DiffTo is the range of the parent's own commits (for context only).
	DiffFrom string `json:"diff_from,omitempty"`
	DiffTo   string `json:"diff_to,omitempty"`
}

// Repo returns the base of project (nil when the parent did not deliver it).
func (b *FollowupBase) Repo(project string) *FollowupRepo {
	if b == nil {
		return nil
	}
	for i := range b.Repos {
		if b.Repos[i].Project == project {
			return &b.Repos[i]
		}
	}
	return nil
}

// Validate enforces 00-followup.json invariants.
func (b *FollowupBase) Validate() error {
	if b.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", b.SchemaVersion)
	}
	if strings.TrimSpace(b.ParentRunID) == "" {
		return fmt.Errorf("parent_run_id is required")
	}
	if len(b.Repos) == 0 {
		return fmt.Errorf("repos must not be empty")
	}
	for i, r := range b.Repos {
		if strings.TrimSpace(r.Project) == "" || strings.TrimSpace(r.BaseSHA) == "" {
			return fmt.Errorf("repos[%d]: project and base_sha are required", i)
		}
		switch r.Mode {
		case FollowupUpdateBranch:
			if strings.TrimSpace(r.TargetBranch) == "" {
				return fmt.Errorf("repos[%d] (%s): target_branch is required for update_branch", i, r.Project)
			}
		case FollowupNewBranch:
		default:
			return fmt.Errorf("repos[%d] (%s): invalid mode %q", i, r.Project, r.Mode)
		}
	}
	return nil
}

// DeltaSpec is Contract G (05-delta-spec.json): the triage of operator feedback on a
// delivered run into surgical, verifiable items.
type DeltaSpec struct {
	SchemaVersion int         `json:"schema_version"`
	RunID         string      `json:"run_id"`
	ParentRunID   string      `json:"parent_run_id"`
	Summary       string      `json:"summary"`
	Items         []DeltaItem `json:"items"`
	Questions     []string    `json:"questions"`
}

// DeltaItem is one reported problem or adjustment.
type DeltaItem struct {
	ID                  string       `json:"id"`
	Kind                string       `json:"kind"` // bug | adjust | new_scope
	Project             string       `json:"project"`
	Summary             string       `json:"summary"`
	RootCauseHypothesis string       `json:"root_cause_hypothesis"`
	Files               []FileChange `json:"files"`
	Verify              []string     `json:"verify"`
	Evidence            string       `json:"evidence"`
}

// Executable reports whether the item runs in this follow-up (new_scope never does).
func (d DeltaItem) Executable() bool { return d.Kind == DeltaKindBug || d.Kind == DeltaKindAdjust }

// Validate enforces Contract G invariants. allowedProjects are the projects delivered by the
// parent run (a follow-up never reaches other repositories).
func (d *DeltaSpec) Validate(allowedProjects []string) error {
	if d.SchemaVersion != 1 {
		return fmt.Errorf("schema_version must be 1, got %d", d.SchemaVersion)
	}
	if strings.TrimSpace(d.RunID) == "" {
		return fmt.Errorf("run_id is required")
	}
	if len(d.Items) == 0 {
		return fmt.Errorf("items must not be empty")
	}
	if len(d.Questions) > MaxTriageQuestions {
		return fmt.Errorf("questions must have at most %d entries, got %d", MaxTriageQuestions, len(d.Questions))
	}
	allowed := make(map[string]bool, len(allowedProjects))
	for _, p := range allowedProjects {
		allowed[p] = true
	}
	seen := make(map[string]bool, len(d.Items))
	for i, it := range d.Items {
		if strings.TrimSpace(it.ID) == "" || strings.TrimSpace(it.Summary) == "" {
			return fmt.Errorf("items[%d]: id and summary are required", i)
		}
		if seen[it.ID] {
			return fmt.Errorf("items[%d]: duplicate id %q", i, it.ID)
		}
		seen[it.ID] = true
		switch it.Kind {
		case DeltaKindBug, DeltaKindAdjust:
		case DeltaKindNewScope:
			continue // never executed: no project/files required
		default:
			return fmt.Errorf("items[%d] (%s): invalid kind %q", i, it.ID, it.Kind)
		}
		if len(allowed) > 0 && !allowed[it.Project] {
			return fmt.Errorf("items[%d] (%s): project %q was not delivered by the parent run", i, it.ID, it.Project)
		}
		if len(it.Files) == 0 {
			return fmt.Errorf("items[%d] (%s): files must not be empty", i, it.ID)
		}
		for j, f := range it.Files {
			if err := validateRelPath(f.Path); err != nil {
				return fmt.Errorf("items[%d].files[%d]: %w", i, j, err)
			}
			switch f.Action {
			case "create", "modify", "delete":
			default:
				return fmt.Errorf("items[%d].files[%d] (%s): invalid action %q", i, j, f.Path, f.Action)
			}
			if strings.TrimSpace(f.Intent) == "" {
				return fmt.Errorf("items[%d].files[%d] (%s): intent is required", i, j, f.Path)
			}
		}
	}
	return nil
}

// ExecutableItems returns the bug/adjust items in input order.
func (d *DeltaSpec) ExecutableItems() []DeltaItem {
	var out []DeltaItem
	for _, it := range d.Items {
		if it.Executable() {
			out = append(out, it)
		}
	}
	return out
}

// NewScopeItems returns the items that must become a separate demand.
func (d *DeltaSpec) NewScopeItems() []DeltaItem {
	var out []DeltaItem
	for _, it := range d.Items {
		if it.Kind == DeltaKindNewScope {
			out = append(out, it)
		}
	}
	return out
}

func validateRelPath(p string) error {
	p = strings.TrimSpace(p)
	if p == "" {
		return fmt.Errorf("path is required")
	}
	clean := path.Clean(strings.ReplaceAll(p, "\\", "/"))
	if strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("path %q must be relative to the project", p)
	}
	if clean == "AGENTS.md" || clean == ".bitrail" || strings.HasPrefix(clean, ".bitrail/") {
		return fmt.Errorf("path %q is BitRail memory (only Consolidate writes it)", p)
	}
	return nil
}

// FollowupSpecInput carries the parent data used to synthesize the follow-up Spec.
type FollowupSpecInput struct {
	RunID       string
	Seq         int
	Parent      *Spec
	ParentRunID string
}

// ToSpec converts the executable items into a Contract C Spec deterministically (0 tokens),
// so Execute, Gate 1, Blind Critic and Delivery run unchanged. Returns nil when there is no
// executable item.
func (d *DeltaSpec) ToSpec(in FollowupSpecInput) *Spec {
	items := d.ExecutableItems()
	if len(items) == 0 {
		return nil
	}

	commitType := "fix"
	hasBug := false
	for _, it := range items {
		if it.Kind == DeltaKindBug {
			hasBug = true
		}
	}
	parentTitle := "follow-up"
	branchSlug := fmt.Sprintf("followup-%d", in.Seq)
	var parentOrder []string
	parentVerify := map[string][]string{}
	var constraints, priorities []string
	if p := in.Parent; p != nil {
		parentTitle = p.Title
		if !hasBug && p.CommitType != "" {
			commitType = p.CommitType
		}
		if p.BranchSlug != "" {
			branchSlug = fmt.Sprintf("%s-fu%d", p.BranchSlug, in.Seq)
		}
		parentOrder = p.ExecutionOrder
		for _, cp := range p.ChangePlan {
			parentVerify[cp.Project] = cp.VerificationCommands
		}
		constraints = append(constraints, p.Constraints...)
		priorities = append(priorities, p.Priorities...)
	}
	constraints = append(constraints,
		"Follow-up: alterar SOMENTE o necessário para os itens abaixo; não reavaliar nem refatorar o restante da entrega anterior.",
	)

	// Files per project, merged by path (first action wins, intents concatenated by item id).
	type fileAcc struct {
		change  FileChange
		intents []string
	}
	byProject := map[string][]*fileAcc{}
	index := map[string]*fileAcc{}
	verify := map[string][]string{}
	var summaries []string
	var doneWhen []DoneWhenItem
	for _, it := range items {
		summaries = append(summaries, fmt.Sprintf("[%s] %s", it.ID, it.Summary))
		dw := DoneWhenItem{Criterion: fmt.Sprintf("[%s] %s", it.ID, it.Summary)}
		if len(it.Verify) > 0 {
			dw.Criterion += " — verificar: `" + strings.Join(it.Verify, "`, `") + "`"
		}
		doneWhen = append(doneWhen, dw)
		for _, f := range it.Files {
			key := it.Project + "\x00" + path.Clean(f.Path)
			acc, ok := index[key]
			if !ok {
				acc = &fileAcc{change: FileChange{Path: path.Clean(f.Path), Action: f.Action}}
				index[key] = acc
				byProject[it.Project] = append(byProject[it.Project], acc)
			}
			acc.intents = append(acc.intents, fmt.Sprintf("[%s] %s", it.ID, strings.TrimSpace(f.Intent)))
		}
		verify[it.Project] = appendUnique(verify[it.Project], it.Verify...)
	}

	// Execution order: parent order first, then any remaining project sorted.
	var order []string
	seen := map[string]bool{}
	for _, p := range parentOrder {
		if _, ok := byProject[p]; ok && !seen[p] {
			order = append(order, p)
			seen[p] = true
		}
	}
	var rest []string
	for p := range byProject {
		if !seen[p] {
			rest = append(rest, p)
		}
	}
	sort.Strings(rest)
	order = append(order, rest...)

	plans := make([]ProjectChangePlan, 0, len(order))
	for _, p := range order {
		files := make([]FileChange, 0, len(byProject[p]))
		for _, acc := range byProject[p] {
			fc := acc.change
			fc.Intent = strings.Join(acc.intents, "; ")
			files = append(files, fc)
		}
		plans = append(plans, ProjectChangePlan{
			Project:              p,
			Files:                files,
			VerificationCommands: appendUnique(append([]string(nil), verify[p]...), parentVerify[p]...),
		})
	}

	var nonGoals []string
	for _, it := range d.NewScopeItems() {
		nonGoals = append(nonGoals, fmt.Sprintf("[%s] %s (novo escopo: abrir nova demanda)", it.ID, it.Summary))
	}
	var risks []string
	for _, it := range items {
		if h := strings.TrimSpace(it.RootCauseHypothesis); h != "" {
			risks = append(risks, fmt.Sprintf("[%s] causa provável: %s", it.ID, h))
		}
		if e := strings.TrimSpace(it.Evidence); e != "" {
			risks = append(risks, fmt.Sprintf("[%s] evidência: %s", it.ID, e))
		}
	}

	for _, q := range d.Questions {
		if q = strings.TrimSpace(q); q != "" {
			risks = append(risks, "Pergunta em aberto (responda via Revisar ou aprove assumindo o default): "+q)
		}
	}

	objective := fmt.Sprintf("Ajustes pós-entrega da run `%s`: %s", in.ParentRunID, strings.Join(summaries, "; "))
	if s := strings.TrimSpace(d.Summary); s != "" {
		objective = s + "\n\n" + objective
	}
	return &Spec{
		SchemaVersion:  1,
		RunID:          in.RunID,
		Title:          fmt.Sprintf("follow-up %d: %s", in.Seq, parentTitle),
		CommitType:     commitType,
		BranchSlug:     branchSlug,
		Objective:      objective,
		NonGoals:       nonGoals,
		Priorities:     priorities,
		Constraints:    constraints,
		ExecutionOrder: order,
		ChangePlan:     plans,
		Risks:          risks,
		DoneWhen:       doneWhen,
	}
}

func appendUnique(dst []string, vals ...string) []string {
	for _, v := range vals {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		dup := false
		for _, d := range dst {
			if d == v {
				dup = true
				break
			}
		}
		if !dup {
			dst = append(dst, v)
		}
	}
	return dst
}

// DeltaSpecJSONSchema is the native structured-output schema of Contract G.
const DeltaSpecJSONSchema = `{"type":"object","required":["schema_version","run_id","parent_run_id","summary","items","questions"],"properties":{"schema_version":{"type":"integer","const":1},"run_id":{"type":"string"},"parent_run_id":{"type":"string"},"summary":{"type":"string"},"items":{"type":"array","minItems":1,"items":{"type":"object","required":["id","kind","project","summary","root_cause_hypothesis","files","verify","evidence"],"properties":{"id":{"type":"string"},"kind":{"type":"string","enum":["bug","adjust","new_scope"]},"project":{"type":"string"},"summary":{"type":"string"},"root_cause_hypothesis":{"type":"string"},"files":{"type":"array","items":{"type":"object","required":["path","action","intent"],"properties":{"path":{"type":"string"},"action":{"type":"string","enum":["create","modify","delete"]},"intent":{"type":"string"}}}},"verify":{"type":"array","items":{"type":"string"}},"evidence":{"type":"string"}}}},"questions":{"type":"array","maxItems":3,"items":{"type":"string"}}}}`
