package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"bitrail/internal/core/proc"
)

// addColumns upgrades databases created before ownership and verification tracking.
func addColumns(db *sql.DB) error {
	for _, col := range []string{"owner", "base_json", "verified_state"} {
		_, err := db.Exec("ALTER TABLE demands ADD COLUMN " + col + " TEXT NOT NULL DEFAULT ''")
		if err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return fmt.Errorf("add column demands.%s: %w", col, err)
		}
	}
	return nil
}

// Owner returns the proc token of the instance that last claimed the demand.
func (s *Store) Owner(ctx context.Context, id string) (string, error) {
	var owner string
	err := s.db.QueryRowContext(ctx, "SELECT owner FROM demands WHERE id = ?", id).Scan(&owner)
	return owner, err
}

// ClaimDemand atomically hands the demand to owner and marks it executing. It fails
// (false) while another live instance is running it.
func (s *Store) ClaimDemand(ctx context.Context, id, owner string) (bool, error) {
	var current, phase string
	if err := s.db.QueryRowContext(ctx, "SELECT owner, phase FROM demands WHERE id = ?", id).Scan(&current, &phase); err != nil {
		return false, err
	}
	if current != owner && RunningPhase(DemandPhase(phase)) && proc.Alive(current) {
		return false, nil
	}
	res, err := s.db.ExecContext(ctx, "UPDATE demands SET owner = ?, phase = ? WHERE id = ? AND owner = ? AND phase = ?", owner, string(PhaseExecuting), id, current, phase)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// RunningPhase reports whether some process is expected to be working on the demand.
func RunningPhase(p DemandPhase) bool {
	return !p.IsTerminal() && p != PhaseBlocked
}

// Verification holds what a later resume needs to know about earlier checks.
type Verification struct {
	Base  map[string]string // project alias -> commit the demand started from
	State string            // worktree fingerprint at the last successful verification
}

// GetVerification returns the stored verification data of a demand.
func (s *Store) GetVerification(ctx context.Context, id string) (Verification, error) {
	var v Verification
	var base string
	err := s.db.QueryRowContext(ctx, "SELECT base_json, verified_state FROM demands WHERE id = ?", id).Scan(&base, &v.State)
	if err != nil {
		return v, err
	}
	if base != "" {
		err = json.Unmarshal([]byte(base), &v.Base)
	}
	return v, err
}

// SetBase records the starting commit of each project of a demand.
func (s *Store) SetBase(ctx context.Context, id string, base map[string]string) error {
	raw, err := json.Marshal(base)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "UPDATE demands SET base_json = ? WHERE id = ?", string(raw), id)
	return err
}

// SetVerifiedState records (or, with "", clears) the last verified worktree fingerprint.
func (s *Store) SetVerifiedState(ctx context.Context, id, state string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE demands SET verified_state = ? WHERE id = ?", state, id)
	return err
}

// ReconcileOrphanedDemands cancels non-terminal demands whose owning process is gone,
// so a fresh launch never shows ghost "executing" rows. Demands of other live instances
// are left alone. A non-empty leaving token also releases that instance's own demands.
func (s *Store) ReconcileOrphanedDemands(ctx context.Context, leaving string) (int64, error) {
	phases := []any{
		string(PhaseQueued), string(PhaseBootstrapping), string(PhaseTriaging),
		string(PhaseMapping), string(PhaseAwaitingApproval), string(PhaseExecuting),
		string(PhaseVerifying), string(PhaseBlindCritic), string(PhaseSyncingMemory),
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, owner FROM demands WHERE phase IN (?, ?, ?, ?, ?, ?, ?, ?, ?)", phases...)
	if err != nil {
		return 0, fmt.Errorf("reconcile orphaned demands: %w", err)
	}
	type claim struct{ id, owner string }
	var orphans []claim
	for rows.Next() {
		var c claim
		if err := rows.Scan(&c.id, &c.owner); err != nil {
			rows.Close()
			return 0, fmt.Errorf("reconcile orphaned demands: %w", err)
		}
		if (leaving != "" && c.owner == leaving) || !proc.Alive(c.owner) {
			orphans = append(orphans, c)
		}
	}
	// Close before writing: the pool has a single connection.
	if err := rows.Close(); err != nil {
		return 0, err
	}

	now := formatTime(time.Now().UTC())
	var total int64
	for _, c := range orphans {
		args := append([]any{string(PhaseCancelled), now, now, c.id, c.owner}, phases...)
		res, err := s.db.ExecContext(ctx, `
			UPDATE demands
			SET phase = ?, needs_input = 0,
			    error_msg = CASE WHEN error_msg = '' THEN 'interrupted: previous bitrail process exited' ELSE error_msg END,
			    updated_at = ?, finished_at = ?
			WHERE id = ? AND owner = ? AND phase IN (?, ?, ?, ?, ?, ?, ?, ?, ?)`, args...)
		if err != nil {
			return total, fmt.Errorf("reconcile demand %s: %w", c.id, err)
		}
		n, _ := res.RowsAffected()
		total += n
	}
	// Sessions of demands nobody is running anymore are over too.
	_, _ = s.db.ExecContext(ctx, `
		UPDATE sessions SET status = 'exited', ended_at = ?
		WHERE status IN ('running', 'waiting_input')
		  AND demand_id IN (SELECT id FROM demands WHERE phase IN (?, ?, ?, ?))`,
		now, string(PhaseDone), string(PhaseFailed), string(PhaseCancelled), string(PhaseBlocked))
	return total, nil
}
