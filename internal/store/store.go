package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RunState represents the deterministic FSM state of a BitRail run.
type RunState string

const (
	StatePreflight                RunState = "PREFLIGHT"
	StateInspect                  RunState = "INSPECT"
	StateDiscovery                RunState = "DISCOVERY"
	StateAwaitingAnswers          RunState = "AWAITING_ANSWERS"
	StateSpec                     RunState = "SPEC"
	StateAwaitingSpecApproval     RunState = "AWAITING_SPEC_APPROVAL"
	StateExecute                  RunState = "EXECUTE"
	StateGate1                    RunState = "GATE1"
	StateCritic                   RunState = "CRITIC"
	StateConsolidate              RunState = "CONSOLIDATE"
	StateAwaitingDeliveryApproval RunState = "AWAITING_DELIVERY_APPROVAL"
	StateDelivery                 RunState = "DELIVERY"
	StateEscalated                RunState = "ESCALATED"
	StateCancelled                RunState = "CANCELLED"
	StateDone                     RunState = "DONE"
	StateError                    RunState = "ERROR"
)

// RunMeta is persisted at ~/.bitrail/runs/<run_id>/meta.json.
type RunMeta struct {
	SchemaVersion     int       `json:"schema_version"`
	RunID             string    `json:"run_id"`
	Prompt            string    `json:"prompt"`
	State             RunState  `json:"state"`
	Agent             string    `json:"agent,omitempty"`
	Profile           string    `json:"profile,omitempty"`
	IntentMode        string    `json:"intent_mode,omitempty"`
	PlanOnly          bool      `json:"plan_only,omitempty"`
	AllowLegacyFast   bool      `json:"allow_legacy_fast,omitempty"`
	OrchestratorModel string    `json:"orchestrator_model,omitempty"`
	ExecutorModel     string    `json:"executor_model,omitempty"`
	Projects          []string  `json:"projects"`
	Error             string    `json:"error,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
	// Kind is "followup" for post-delivery adjustment runs (M23); empty means a regular demand.
	Kind string `json:"kind,omitempty"`
	// ParentRunID is the delivered run a follow-up adjusts; ChainRootID is the first run of the
	// chain (the original demand) and FollowupSeq the 1-based position in that chain.
	ParentRunID string `json:"parent_run_id,omitempty"`
	ChainRootID string `json:"chain_root_id,omitempty"`
	FollowupSeq int    `json:"followup_seq,omitempty"`
	// Usage accumulates token/cost telemetry per phase (discovery, spec, execute, critic,
	// consolidate, compaction, repair). Optional: absent in meta.json from older runs.
	Usage map[string]PhaseUsage `json:"usage,omitempty"`
}

// RunKindFollowup marks a post-delivery adjustment run (RunMeta.Kind).
const RunKindFollowup = "followup"

// IsFollowup reports whether the run is a post-delivery adjustment (M23).
func (m *RunMeta) IsFollowup() bool { return m != nil && m.Kind == RunKindFollowup }

// Execution profile identifiers persisted in RunMeta.Profile.
const (
	ProfileInspect  = "inspect"
	ProfileFast     = "fast"
	ProfileStandard = "standard"
	ProfileStrict   = "strict"
)

// NormalizeProfile validates and normalizes an execution profile name ("" -> "standard").
func NormalizeProfile(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	if p == "" {
		return ProfileStandard, nil
	}
	switch p {
	case ProfileInspect, ProfileFast, ProfileStandard, ProfileStrict:
		return p, nil
	default:
		return "", fmt.Errorf("invalid profile %q: expected inspect, fast, standard, or strict", raw)
	}
}

// NormalizeIntentMode validates and normalizes an intent compilation mode ("" -> "direct").
func NormalizeIntentMode(raw string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(raw))
	if m == "" {
		return "direct", nil
	}
	switch m {
	case "direct", "compile", "deep":
		return m, nil
	default:
		return "", fmt.Errorf("invalid intent_mode %q: expected direct, compile, or deep", raw)
	}
}

// PhaseUsage is the accumulated agent telemetry of one phase of a run.
type PhaseUsage struct {
	InputTokens              int64   `json:"input_tokens,omitempty"`
	OutputTokens             int64   `json:"output_tokens,omitempty"`
	CacheReadInputTokens     int64   `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens int64   `json:"cache_creation_input_tokens,omitempty"`
	ReasoningTokens          int64   `json:"reasoning_tokens,omitempty"`
	CostUSD                  float64 `json:"cost_usd,omitempty"`
	NumTurns                 int     `json:"num_turns,omitempty"`
	Calls                    int     `json:"calls,omitempty"`
}

// Add accumulates o into u.
func (u *PhaseUsage) Add(o PhaseUsage) {
	u.InputTokens += o.InputTokens
	u.OutputTokens += o.OutputTokens
	u.CacheReadInputTokens += o.CacheReadInputTokens
	u.CacheCreationInputTokens += o.CacheCreationInputTokens
	u.ReasoningTokens += o.ReasoningTokens
	u.CostUSD += o.CostUSD
	u.NumTurns += o.NumTurns
	u.Calls += o.Calls
}

// FreshTokens returns non-cache-read tokens (input + output + cache creation).
func (u PhaseUsage) FreshTokens() int64 {
	return u.InputTokens + u.OutputTokens + u.CacheCreationInputTokens
}

// TotalTokens is input + output + cache read + cache creation tokens.
func (u PhaseUsage) TotalTokens() int64 {
	return u.InputTokens + u.OutputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
}

// TotalUsage sums the usage of every phase of the run.
func (m *RunMeta) TotalUsage() PhaseUsage {
	var total PhaseUsage
	if m == nil {
		return total
	}
	for _, u := range m.Usage {
		total.Add(u)
	}
	return total
}

// Store manages runs and atomic artifact persistence under ~/.bitrail.
type Store struct {
	baseDir string
	now     func() time.Time
	// createMu serializes run ID allocation within the process; os.Mkdir (exclusive)
	// still guards against other processes.
	createMu sync.Mutex
}

// New creates a Store rooted at baseDir (typically ~/.bitrail).
func New(baseDir string) *Store {
	return &Store{
		baseDir: baseDir,
		now:     time.Now,
	}
}

// BaseDir returns the root directory of the store.
func (s *Store) BaseDir() string {
	return s.baseDir
}

// RunsDir returns the directory containing all run folders.
func (s *Store) RunsDir() string {
	return filepath.Join(s.baseDir, "runs")
}

// RunDir returns the directory for a specific run ID.
func (s *Store) RunDir(runID string) string {
	return filepath.Join(s.RunsDir(), runID)
}

// WriteFileAtomic writes data to a temporary file in the same directory and renames it atomically.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create parent dir %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".bitrail-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file %s: %w", tmpPath, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file %s: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file %s: %w", tmpPath, err)
	}
	if err := os.Chmod(tmpPath, perm); err != nil {
		return fmt.Errorf("chmod temp file %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename temp file to %s: %w", path, err)
	}
	cleanup = false
	return nil
}

// WriteJSONAtomic marshals v as indented JSON and writes it atomically.
func WriteJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json for %s: %w", path, err)
	}
	data = append(data, '\n')
	return WriteFileAtomic(path, data, 0o644)
}

// ReadJSON reads and unmarshals a JSON file into v.
func ReadJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("unmarshal %s: %w", path, err)
	}
	return nil
}

var (
	mentionRe  = regexp.MustCompile(`(?:^|\s)@[a-zA-Z0-9_-]+`)
	nonAlnumRe = regexp.MustCompile(`[^a-z0-9]+`)
)

// Slugify derives a short kebab-case slug from a prompt, ignoring @project mentions.
func Slugify(prompt string) string {
	cleaned := mentionRe.ReplaceAllString(prompt, " ")
	cleaned = strings.ToLower(strings.TrimSpace(cleaned))
	cleaned = nonAlnumRe.ReplaceAllString(cleaned, "-")
	cleaned = strings.Trim(cleaned, "-")
	if cleaned == "" {
		return "demand"
	}
	const maxLen = 40
	if len(cleaned) > maxLen {
		cleaned = strings.TrimRight(cleaned[:maxLen], "-")
		if cleaned == "" {
			return "demand"
		}
	}
	return cleaned
}

// CreateRun allocates a new sequential run ID (YYYY-MM-DD_NN-<slug>), creates its directory,
// and writes meta.json atomically.
func (s *Store) CreateRun(prompt string, projects []string, agent, orchModel, execModel string) (*RunMeta, error) {
	return s.createRun(prompt, Slugify(prompt), projects, agent, orchModel, execModel, nil)
}

// FollowupLink identifies the parent of a follow-up run (M23).
type FollowupLink struct {
	ParentRunID string
	ChainRootID string
	Seq         int
	// ParentSlug is the slug part of the parent run id; the follow-up id becomes
	// YYYY-MM-DD_NN-<parent-slug>-fu<seq>.
	ParentSlug string
}

// CreateFollowupRun allocates a follow-up run linked to its delivered parent. The prompt is
// the operator feedback; the parent run directory is never touched.
func (s *Store) CreateFollowupRun(feedback string, projects []string, agent, orchModel, execModel string, link FollowupLink) (*RunMeta, error) {
	if strings.TrimSpace(link.ParentRunID) == "" || link.Seq < 1 {
		return nil, fmt.Errorf("follow-up requires parent run id and seq >= 1")
	}
	base := strings.TrimSpace(link.ParentSlug)
	if base == "" {
		base = "demand"
	}
	const maxBase = 34
	if len(base) > maxBase {
		base = strings.TrimRight(base[:maxBase], "-")
	}
	slug := fmt.Sprintf("%s-fu%d", base, link.Seq)
	return s.createRun(feedback, slug, projects, agent, orchModel, execModel, &link)
}

// RunSlug returns the slug part of a run id (YYYY-MM-DD_NN-<slug>).
func RunSlug(runID string) string {
	if i := strings.Index(runID, "-"); i >= 0 {
		rest := runID[i+1:]
		// Skip the remaining date parts and the _NN sequence.
		if j := strings.Index(rest, "_"); j >= 0 {
			rest = rest[j+1:]
			if k := strings.Index(rest, "-"); k >= 0 {
				return rest[k+1:]
			}
		}
	}
	return runID
}

func (s *Store) createRun(prompt, slug string, projects []string, agent, orchModel, execModel string, link *FollowupLink) (*RunMeta, error) {
	if err := os.MkdirAll(s.RunsDir(), 0o755); err != nil {
		return nil, fmt.Errorf("create runs dir: %w", err)
	}

	s.createMu.Lock()
	defer s.createMu.Unlock()

	now := s.now().UTC()
	datePrefix := now.Format("2006-01-02")
	nextSeq, err := s.nextSequenceForDate(datePrefix)
	if err != nil {
		return nil, err
	}

	// Concurrent runs: the run dir is claimed with an exclusive Mkdir, so two runs never
	// share an ID (another process may have taken the sequence → try the next one).
	var runID string
	for attempt := 0; ; attempt++ {
		runID = fmt.Sprintf("%s_%02d-%s", datePrefix, nextSeq+attempt, slug)
		err := os.Mkdir(s.RunDir(runID), 0o755)
		if err == nil {
			break
		}
		if !os.IsExist(err) || attempt >= 1000 {
			return nil, fmt.Errorf("create run dir %s: %w", s.RunDir(runID), err)
		}
	}

	projCopy := make([]string, len(projects))
	copy(projCopy, projects)

	meta := &RunMeta{
		SchemaVersion:     1,
		RunID:             runID,
		Prompt:            prompt,
		State:             StatePreflight,
		Agent:             agent,
		OrchestratorModel: orchModel,
		ExecutorModel:     execModel,
		Projects:          projCopy,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if link != nil {
		meta.Kind = RunKindFollowup
		meta.ParentRunID = link.ParentRunID
		meta.ChainRootID = link.ChainRootID
		meta.FollowupSeq = link.Seq
	}

	if err := s.SaveMeta(meta); err != nil {
		return nil, err
	}
	return meta, nil
}

func (s *Store) nextSequenceForDate(datePrefix string) (int, error) {
	entries, err := os.ReadDir(s.RunsDir())
	if err != nil {
		if os.IsNotExist(err) {
			return 1, nil
		}
		return 0, fmt.Errorf("read runs dir: %w", err)
	}

	prefix := datePrefix + "_"
	maxSeq := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		rest := strings.TrimPrefix(name, prefix)
		dashIdx := strings.IndexByte(rest, '-')
		if dashIdx <= 0 {
			continue
		}
		seq, err := strconv.Atoi(rest[:dashIdx])
		if err != nil {
			continue
		}
		if seq > maxSeq {
			maxSeq = seq
		}
	}
	return maxSeq + 1, nil
}

// SaveMeta updates UpdatedAt and writes meta.json atomically.
func (s *Store) SaveMeta(meta *RunMeta) error {
	if meta == nil || meta.RunID == "" {
		return fmt.Errorf("invalid run meta: run_id is required")
	}
	meta.UpdatedAt = s.now().UTC()
	return WriteJSONAtomic(filepath.Join(s.RunDir(meta.RunID), "meta.json"), meta)
}

// LoadMeta reads meta.json for runID.
func (s *Store) LoadMeta(runID string) (*RunMeta, error) {
	if err := validateSingleSegment(runID); err != nil {
		return nil, fmt.Errorf("invalid run_id: %w", err)
	}
	var meta RunMeta
	if err := ReadJSON(filepath.Join(s.RunDir(runID), "meta.json"), &meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

// WriteArtifact writes a named artifact file atomically inside the run directory.
func (s *Store) WriteArtifact(runID, filename string, data []byte) error {
	if err := validateSingleSegment(runID); err != nil {
		return fmt.Errorf("invalid run_id: %w", err)
	}
	if err := validateSingleSegment(filename); err != nil {
		return fmt.Errorf("invalid artifact filename: %w", err)
	}
	return WriteFileAtomic(filepath.Join(s.RunDir(runID), filename), data, 0o644)
}

// WriteJSONArtifact marshals v and writes it atomically into the run directory.
func (s *Store) WriteJSONArtifact(runID, filename string, v any) error {
	if err := validateSingleSegment(runID); err != nil {
		return fmt.Errorf("invalid run_id: %w", err)
	}
	if err := validateSingleSegment(filename); err != nil {
		return fmt.Errorf("invalid artifact filename: %w", err)
	}
	return WriteJSONAtomic(filepath.Join(s.RunDir(runID), filename), v)
}

// ReadArtifact reads a named artifact from the run directory.
func (s *Store) ReadArtifact(runID, filename string) ([]byte, error) {
	if err := validateSingleSegment(runID); err != nil {
		return nil, fmt.Errorf("invalid run_id: %w", err)
	}
	if err := validateSingleSegment(filename); err != nil {
		return nil, fmt.Errorf("invalid artifact filename: %w", err)
	}
	return os.ReadFile(filepath.Join(s.RunDir(runID), filename))
}

// artifactPath validates runID/filename and returns the artifact path.
func (s *Store) artifactPath(runID, filename string) (string, error) {
	if err := validateSingleSegment(runID); err != nil {
		return "", fmt.Errorf("invalid run_id: %w", err)
	}
	if err := validateSingleSegment(filename); err != nil {
		return "", fmt.Errorf("invalid artifact filename: %w", err)
	}
	return filepath.Join(s.RunDir(runID), filename), nil
}

// StatArtifact returns file info for a named artifact (cheap change detection for caches).
func (s *Store) StatArtifact(runID, filename string) (os.FileInfo, error) {
	p, err := s.artifactPath(runID, filename)
	if err != nil {
		return nil, err
	}
	return os.Stat(p)
}

// ReadArtifactTail reads at most the last maxBytes of a named artifact, starting at a line
// boundary when the file is truncated (maxBytes <= 0 reads the whole file).
func (s *Store) ReadArtifactTail(runID, filename string, maxBytes int64) ([]byte, error) {
	p, err := s.artifactPath(runID, filename)
	if err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		return os.ReadFile(p)
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() <= maxBytes {
		return io.ReadAll(f)
	}
	buf := make([]byte, maxBytes)
	if _, err := f.ReadAt(buf, info.Size()-maxBytes); err != nil && err != io.EOF {
		return nil, err
	}
	if nl := bytes.IndexByte(buf, '\n'); nl >= 0 && nl+1 < len(buf) {
		buf = buf[nl+1:]
	}
	return buf, nil
}

// ListRuns returns all runs ordered by UpdatedAt descending (tie-broken by RunID descending).
func (s *Store) ListRuns() ([]RunMeta, error) {
	entries, err := os.ReadDir(s.RunsDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read runs dir: %w", err)
	}

	runs := make([]RunMeta, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		meta, err := s.LoadMeta(entry.Name())
		if err != nil {
			continue
		}
		runs = append(runs, *meta)
	}

	sort.Slice(runs, func(i, j int) bool {
		if !runs[i].UpdatedAt.Equal(runs[j].UpdatedAt) {
			return runs[i].UpdatedAt.After(runs[j].UpdatedAt)
		}
		return runs[i].RunID > runs[j].RunID
	})
	return runs, nil
}

func validateSingleSegment(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("empty or relative segment %q", name)
	}
	if strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("path separators not allowed in %q", name)
	}
	return nil
}
