package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// DemandPhase enumerates the canonical Control Plane FSM states from BITRAIL_EVOLUTION_SPEC.md.
type DemandPhase string

const (
	PhaseQueued           DemandPhase = "queued"
	PhaseBootstrapping    DemandPhase = "bootstrapping"
	PhaseTriaging         DemandPhase = "triaging"
	PhaseMapping          DemandPhase = "mapping"
	PhaseAwaitingApproval DemandPhase = "awaiting_approval"
	PhaseExecuting        DemandPhase = "executing"
	PhaseVerifying        DemandPhase = "verifying"
	PhaseBlindCritic      DemandPhase = "blind_critic"
	PhaseSyncingMemory    DemandPhase = "syncing_memory"
	PhaseDone             DemandPhase = "done"
	PhaseBlocked          DemandPhase = "blocked"
	PhaseFailed           DemandPhase = "failed"
	PhaseCancelled        DemandPhase = "cancelled"
)

// IsTerminal reports whether the phase represents a finished demand.
func (p DemandPhase) IsTerminal() bool {
	switch p {
	case PhaseDone, PhaseFailed, PhaseCancelled:
		return true
	default:
		return false
	}
}

// Demand is the persisted root entity for a user demand managed by the Control Plane.
type Demand struct {
	ID           string      `json:"id"`
	Prompt       string      `json:"prompt"`
	Projects     []string    `json:"projects"`
	Lane         string      `json:"lane"`
	Agent        string      `json:"agent"`
	Phase        DemandPhase `json:"phase"`
	NeedsInput   bool        `json:"needs_input"`
	PlanJSON     string      `json:"plan_json,omitempty"`
	WorktreePath string      `json:"worktree_path,omitempty"`
	Branch       string      `json:"branch,omitempty"`
	GateRetries  int         `json:"gate_retries"`
	ErrorMsg     string      `json:"error_msg,omitempty"`
	CreatedAt    time.Time   `json:"created_at"`
	UpdatedAt    time.Time   `json:"updated_at"`
	FinishedAt   *time.Time  `json:"finished_at,omitempty"`
}

// Session represents a live or historical CLI process (PTY or isolated) tied to a demand.
type Session struct {
	ID              string     `json:"id"`
	DemandID        string     `json:"demand_id"`
	Role            string     `json:"role"` // triage | architect | executor | critic | librarian
	Agent           string     `json:"agent"`
	Model           string     `json:"model"`
	NativeSessionID string     `json:"native_session_id,omitempty"`
	WorkDir         string     `json:"work_dir"`
	LogPath         string     `json:"log_path,omitempty"`
	Status          string     `json:"status"` // running | waiting_input | exited | killed
	ExitCode        int        `json:"exit_code"`
	UserTurns       int        `json:"user_turns"`
	TotalTokens     int64      `json:"total_tokens"`
	CostUSD         float64    `json:"cost_usd"`
	StartedAt       time.Time  `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at,omitempty"`
}

// GateRun persists a single deterministic verification gate execution and its retry attempt.
type GateRun struct {
	ID         int64     `json:"id"`
	DemandID   string    `json:"demand_id"`
	Attempt    int       `json:"attempt"`
	GateName   string    `json:"gate_name"`
	Command    string    `json:"command"`
	ExitCode   int       `json:"exit_code"`
	DurationMs int64     `json:"duration_ms"`
	OutputTail string    `json:"output_tail,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// EventRecord is an audit log entry persisted for demand lifecycle replay / SSE catch-up.
type EventRecord struct {
	ID        int64     `json:"id"`
	DemandID  string    `json:"demand_id"`
	Type      string    `json:"type"`
	Phase     string    `json:"phase,omitempty"`
	Message   string    `json:"message,omitempty"`
	DataJSON  string    `json:"data_json,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Store provides concurrent SQLite (WAL mode) persistence for the BitRail Control Plane.
type Store struct {
	db   *sql.DB
	path string
}

// Open initializes (or opens) a SQLite database in WAL mode at dbPath.
// Pass ":memory:" for ephemeral test databases.
func Open(dbPath string) (*Store, error) {
	if dbPath == "" {
		return nil, errors.New("dbPath is required")
	}
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create sqlite parent dir: %w", err)
		}
	}

	dsn := dbPath
	if dbPath != ":memory:" {
		dsn = fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)", filepath.ToSlash(dbPath))
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}

	// Single writer connection prevents SQLITE_BUSY under concurrent goroutines on Windows/Unix.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := configurePragmas(db, dbPath == ":memory:"); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db, path: dbPath}, nil
}

func configurePragmas(db *sql.DB, inMemory bool) error {
	pragmas := []string{
		"PRAGMA foreign_keys = ON;",
		"PRAGMA busy_timeout = 5000;",
	}
	if !inMemory {
		pragmas = append(pragmas,
			"PRAGMA journal_mode = WAL;",
			"PRAGMA synchronous = NORMAL;",
		)
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			return fmt.Errorf("apply %s: %w", p, err)
		}
	}
	return nil
}

func migrate(db *sql.DB) error {
	const ddl = `
CREATE TABLE IF NOT EXISTS demands (
	id            TEXT PRIMARY KEY,
	prompt        TEXT NOT NULL,
	projects_json TEXT NOT NULL,
	lane          TEXT NOT NULL,
	agent         TEXT NOT NULL,
	phase         TEXT NOT NULL,
	needs_input   INTEGER NOT NULL DEFAULT 0,
	plan_json     TEXT NOT NULL DEFAULT '',
	worktree_path TEXT NOT NULL DEFAULT '',
	branch        TEXT NOT NULL DEFAULT '',
	gate_retries  INTEGER NOT NULL DEFAULT 0,
	error_msg     TEXT NOT NULL DEFAULT '',
	created_at    TEXT NOT NULL,
	updated_at    TEXT NOT NULL,
	finished_at   TEXT
);

CREATE TABLE IF NOT EXISTS sessions (
	id                TEXT PRIMARY KEY,
	demand_id         TEXT NOT NULL REFERENCES demands(id) ON DELETE CASCADE,
	role              TEXT NOT NULL,
	agent             TEXT NOT NULL,
	model             TEXT NOT NULL DEFAULT '',
	native_session_id TEXT NOT NULL DEFAULT '',
	work_dir          TEXT NOT NULL DEFAULT '',
	log_path          TEXT NOT NULL DEFAULT '',
	status            TEXT NOT NULL,
	exit_code         INTEGER NOT NULL DEFAULT 0,
	user_turns        INTEGER NOT NULL DEFAULT 0,
	total_tokens      INTEGER NOT NULL DEFAULT 0,
	cost_usd          REAL NOT NULL DEFAULT 0,
	started_at        TEXT NOT NULL,
	ended_at          TEXT
);

CREATE INDEX IF NOT EXISTS idx_sessions_demand ON sessions(demand_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_native ON sessions(native_session_id);

CREATE TABLE IF NOT EXISTS gate_runs (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	demand_id   TEXT NOT NULL REFERENCES demands(id) ON DELETE CASCADE,
	attempt     INTEGER NOT NULL,
	gate_name   TEXT NOT NULL,
	command     TEXT NOT NULL,
	exit_code   INTEGER NOT NULL,
	duration_ms INTEGER NOT NULL,
	output_tail TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_gate_runs_demand ON gate_runs(demand_id, attempt, id);

CREATE TABLE IF NOT EXISTS events (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	demand_id  TEXT NOT NULL DEFAULT '',
	type       TEXT NOT NULL,
	phase      TEXT NOT NULL DEFAULT '',
	message    TEXT NOT NULL DEFAULT '',
	data_json  TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_events_demand ON events(demand_id, id DESC);
`
	if _, err := db.Exec(ddl); err != nil {
		return fmt.Errorf("migrate sqlite schema: %w", err)
	}
	return nil
}

// Path returns the filesystem path of the SQLite database.
func (s *Store) Path() string { return s.path }

// JournalMode returns the active SQLite journal_mode (expected "wal" on disk).
func (s *Store) JournalMode(ctx context.Context) (string, error) {
	var mode string
	err := s.db.QueryRowContext(ctx, "PRAGMA journal_mode;").Scan(&mode)
	return mode, err
}

// Close closes the underlying SQLite connection cleanly.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// CreateDemand inserts a new demand record.
func (s *Store) CreateDemand(ctx context.Context, d *Demand) error {
	now := time.Now().UTC()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = now
	}
	if d.UpdatedAt.IsZero() {
		d.UpdatedAt = now
	}
	projBytes, err := json.Marshal(d.Projects)
	if err != nil {
		return fmt.Errorf("marshal projects: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO demands (
			id, prompt, projects_json, lane, agent, phase, needs_input,
			plan_json, worktree_path, branch, gate_retries, error_msg,
			created_at, updated_at, finished_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID, d.Prompt, string(projBytes), d.Lane, d.Agent, string(d.Phase),
		boolToInt(d.NeedsInput), d.PlanJSON, d.WorktreePath, d.Branch,
		d.GateRetries, d.ErrorMsg, formatTime(d.CreatedAt), formatTime(d.UpdatedAt), formatTimePtr(d.FinishedAt),
	)
	if err != nil {
		return fmt.Errorf("insert demand %s: %w", d.ID, err)
	}
	return nil
}

// UpdateDemand persists changes to an existing demand.
func (s *Store) UpdateDemand(ctx context.Context, d *Demand) error {
	d.UpdatedAt = time.Now().UTC()
	projBytes, err := json.Marshal(d.Projects)
	if err != nil {
		return fmt.Errorf("marshal projects: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `
		UPDATE demands SET
			projects_json = ?, lane = ?, agent = ?, phase = ?, needs_input = ?,
			plan_json = ?, worktree_path = ?, branch = ?, gate_retries = ?,
			error_msg = ?, updated_at = ?, finished_at = ?
		WHERE id = ?`,
		string(projBytes), d.Lane, d.Agent, string(d.Phase), boolToInt(d.NeedsInput),
		d.PlanJSON, d.WorktreePath, d.Branch, d.GateRetries,
		d.ErrorMsg, formatTime(d.UpdatedAt), formatTimePtr(d.FinishedAt), d.ID,
	)
	if err != nil {
		return fmt.Errorf("update demand %s: %w", d.ID, err)
	}
	return nil
}

// GetDemand fetches a demand by ID.
func (s *Store) GetDemand(ctx context.Context, id string) (*Demand, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, prompt, projects_json, lane, agent, phase, needs_input,
		       plan_json, worktree_path, branch, gate_retries, error_msg,
		       created_at, updated_at, finished_at
		FROM demands WHERE id = ?`, id)
	return scanDemand(row)
}

// ListDemands returns demands ordered from newest to oldest.
func (s *Store) ListDemands(ctx context.Context, limit int) ([]*Demand, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, prompt, projects_json, lane, agent, phase, needs_input,
		       plan_json, worktree_path, branch, gate_retries, error_msg,
		       created_at, updated_at, finished_at
		FROM demands ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list demands: %w", err)
	}
	defer rows.Close()

	var out []*Demand
	for rows.Next() {
		d, err := scanDemand(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeleteDemand removes a demand and its cascaded sessions/gate runs from SQLite.
// Native agent transcripts on disk are left untouched.
func (s *Store) DeleteDemand(ctx context.Context, id string) (bool, error) {
	if id == "" {
		return false, nil
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM demands WHERE id = ?`, id)
	if err != nil {
		return false, fmt.Errorf("delete demand %s: %w", id, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("delete demand rows affected %s: %w", id, err)
	}
	if affected == 0 {
		return false, nil
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM events WHERE demand_id = ?`, id)
	return true, nil
}

// UpsertSession inserts or updates a CLI session record (including its native CLI session_id).
func (s *Store) UpsertSession(ctx context.Context, sess *Session) error {
	if sess.StartedAt.IsZero() {
		sess.StartedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sessions (
			id, demand_id, role, agent, model, native_session_id,
			work_dir, log_path, status, exit_code, user_turns,
			total_tokens, cost_usd, started_at, ended_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			native_session_id = excluded.native_session_id,
			log_path          = excluded.log_path,
			status            = excluded.status,
			exit_code         = excluded.exit_code,
			user_turns        = excluded.user_turns,
			total_tokens      = excluded.total_tokens,
			cost_usd          = excluded.cost_usd,
			ended_at          = excluded.ended_at`,
		sess.ID, sess.DemandID, sess.Role, sess.Agent, sess.Model, sess.NativeSessionID,
		sess.WorkDir, sess.LogPath, sess.Status, sess.ExitCode, sess.UserTurns,
		sess.TotalTokens, sess.CostUSD, formatTime(sess.StartedAt), formatTimePtr(sess.EndedAt),
	)
	if err != nil {
		return fmt.Errorf("upsert session %s: %w", sess.ID, err)
	}
	return nil
}

// SetSessionInput aggregates concurrent workers without overwriting approval,
// blocked or terminal demand flags with a late session event.
func (s *Store) SetSessionInput(ctx context.Context, id, demandID, status string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE sessions SET status = ? WHERE id = ? AND ended_at IS NULL", status, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE demands SET needs_input = EXISTS (SELECT 1 FROM sessions WHERE demand_id = ? AND status = 'waiting_input') WHERE id = ? AND phase = ?", demandID, demandID, PhaseExecuting); err != nil {
		return err
	}
	return tx.Commit()
}

// LatestSessionForDemand returns the most recent session for a demand (optionally filtered by role).
func (s *Store) LatestSessionForDemand(ctx context.Context, demandID, role string) (*Session, error) {
	query := `
		SELECT id, demand_id, role, agent, model, native_session_id,
		       work_dir, log_path, status, exit_code, user_turns,
		       total_tokens, cost_usd, started_at, ended_at
		FROM sessions WHERE demand_id = ?`
	args := []any{demandID}
	if role != "" {
		query += " AND role = ?"
		args = append(args, role)
	}
	query += " ORDER BY started_at DESC LIMIT 1"

	row := s.db.QueryRowContext(ctx, query, args...)
	var sess Session
	var startedRaw string
	var endedRaw sql.NullString
	err := row.Scan(
		&sess.ID, &sess.DemandID, &sess.Role, &sess.Agent, &sess.Model, &sess.NativeSessionID,
		&sess.WorkDir, &sess.LogPath, &sess.Status, &sess.ExitCode, &sess.UserTurns,
		&sess.TotalTokens, &sess.CostUSD, &startedRaw, &endedRaw,
	)
	if err != nil {
		return nil, err
	}
	sess.StartedAt = parseTime(startedRaw)
	sess.EndedAt = parseTimePtr(endedRaw)
	return &sess, nil
}

// RecordGateRun inserts a verification gate execution record.
func (s *Store) RecordGateRun(ctx context.Context, gr *GateRun) error {
	if gr.CreatedAt.IsZero() {
		gr.CreatedAt = time.Now().UTC()
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO gate_runs (
			demand_id, attempt, gate_name, command, exit_code, duration_ms, output_tail, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		gr.DemandID, gr.Attempt, gr.GateName, gr.Command, gr.ExitCode,
		gr.DurationMs, gr.OutputTail, formatTime(gr.CreatedAt),
	)
	if err != nil {
		return fmt.Errorf("insert gate_run: %w", err)
	}
	if id, err := res.LastInsertId(); err == nil {
		gr.ID = id
	}
	return nil
}

// ListGateRuns returns all gate runs for a demand ordered chronologically.
func (s *Store) ListGateRuns(ctx context.Context, demandID string) ([]*GateRun, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, demand_id, attempt, gate_name, command, exit_code, duration_ms, output_tail, created_at
		FROM gate_runs WHERE demand_id = ? ORDER BY attempt ASC, id ASC`, demandID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*GateRun
	for rows.Next() {
		var gr GateRun
		var ts string
		if err := rows.Scan(&gr.ID, &gr.DemandID, &gr.Attempt, &gr.GateName, &gr.Command, &gr.ExitCode, &gr.DurationMs, &gr.OutputTail, &ts); err != nil {
			return nil, err
		}
		gr.CreatedAt = parseTime(ts)
		out = append(out, &gr)
	}
	return out, rows.Err()
}

// ReconcileOrphanedDemands marks any non-terminal demands and running sessions left behind
// by a previous bitrail process as interrupted/cancelled so a fresh launch never shows ghost
// "executing" demands that fail Attach with "not found".
func (s *Store) ReconcileOrphanedDemands(ctx context.Context) (int64, error) {
	now := formatTime(time.Now().UTC())
	res, err := s.db.ExecContext(ctx, `
		UPDATE demands
		SET phase = ?, needs_input = 0,
		    error_msg = CASE WHEN error_msg = '' THEN 'interrupted: previous bitrail process exited' ELSE error_msg END,
		    updated_at = ?, finished_at = ?
		WHERE phase IN (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(PhaseCancelled), now, now,
		string(PhaseQueued), string(PhaseBootstrapping), string(PhaseTriaging),
		string(PhaseMapping), string(PhaseAwaitingApproval), string(PhaseExecuting),
		string(PhaseVerifying), string(PhaseBlindCritic), string(PhaseSyncingMemory),
	)
	if err != nil {
		return 0, fmt.Errorf("reconcile orphaned demands: %w", err)
	}
	_, _ = s.db.ExecContext(ctx, `
		UPDATE sessions SET status = 'exited', ended_at = ?
		WHERE status IN ('running', 'waiting_input')`, now)
	n, _ := res.RowsAffected()
	return n, nil
}

// AppendEvent records a domain event in SQLite for history and replay.
func (s *Store) AppendEvent(ctx context.Context, ev *EventRecord) error {
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now().UTC()
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO events (demand_id, type, phase, message, data_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		ev.DemandID, ev.Type, ev.Phase, ev.Message, ev.DataJSON, formatTime(ev.CreatedAt),
	)
	if err != nil {
		return fmt.Errorf("insert event: %w", err)
	}
	if id, err := res.LastInsertId(); err == nil {
		ev.ID = id
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanDemand(r rowScanner) (*Demand, error) {
	var d Demand
	var projJSON, phaseRaw, createdRaw, updatedRaw string
	var finishedRaw sql.NullString
	var needsInput int
	err := r.Scan(
		&d.ID, &d.Prompt, &projJSON, &d.Lane, &d.Agent, &phaseRaw, &needsInput,
		&d.PlanJSON, &d.WorktreePath, &d.Branch, &d.GateRetries, &d.ErrorMsg,
		&createdRaw, &updatedRaw, &finishedRaw,
	)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(projJSON), &d.Projects)
	d.Phase = DemandPhase(phaseRaw)
	d.NeedsInput = needsInput != 0
	d.CreatedAt = parseTime(createdRaw)
	d.UpdatedAt = parseTime(updatedRaw)
	d.FinishedAt = parseTimePtr(finishedRaw)
	return &d, nil
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func formatTimePtr(t *time.Time) sql.NullString {
	if t == nil || t.IsZero() {
		return sql.NullString{}
	}
	return sql.NullString{String: formatTime(*t), Valid: true}
}

func parseTime(raw string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}
	}
	return t
}

func parseTimePtr(raw sql.NullString) *time.Time {
	if !raw.Valid || raw.String == "" {
		return nil
	}
	t := parseTime(raw.String)
	if t.IsZero() {
		return nil
	}
	return &t
}
