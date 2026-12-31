package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestSQLiteWALAndCRUD(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "bitrail.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	mode, err := st.JournalMode(ctx)
	if err != nil {
		t.Fatalf("JournalMode: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Fatalf("expected WAL mode, got %q", mode)
	}

	d := &Demand{
		ID:       "dem-001",
		Prompt:   "@api add health endpoint",
		Projects: []string{"api"},
		Lane:     "fast",
		Agent:    "claude",
		Phase:    PhaseTriaging,
	}
	if err := st.CreateDemand(ctx, d); err != nil {
		t.Fatalf("CreateDemand: %v", err)
	}

	d.Phase = PhaseExecuting
	d.WorktreePath = "/tmp/wt/dem-001"
	d.Branch = "bitrail/dem-001"
	if err := st.UpdateDemand(ctx, d); err != nil {
		t.Fatalf("UpdateDemand: %v", err)
	}

	got, err := st.GetDemand(ctx, "dem-001")
	if err != nil {
		t.Fatalf("GetDemand: %v", err)
	}
	if got.Phase != PhaseExecuting || got.Branch != "bitrail/dem-001" || len(got.Projects) != 1 || got.Projects[0] != "api" {
		t.Fatalf("unexpected demand: %+v", got)
	}

	sess := &Session{
		ID:              "sess-1",
		DemandID:        "dem-001",
		Role:            "executor",
		Agent:           "claude",
		Model:           "sonnet",
		NativeSessionID: "uuid-native-123",
		WorkDir:         d.WorktreePath,
		Status:          "running",
	}
	if err := st.UpsertSession(ctx, sess); err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}

	latest, err := st.LatestSessionForDemand(ctx, "dem-001", "executor")
	if err != nil {
		t.Fatalf("LatestSessionForDemand: %v", err)
	}
	if latest.NativeSessionID != "uuid-native-123" {
		t.Fatalf("expected native_session_id uuid-native-123, got %q", latest.NativeSessionID)
	}

	if err := st.RecordGateRun(ctx, &GateRun{
		DemandID:   "dem-001",
		Attempt:    1,
		GateName:   "test",
		Command:    "go test ./...",
		ExitCode:   1,
		DurationMs: 250,
		OutputTail: "FAIL pkg/foo",
	}); err != nil {
		t.Fatalf("RecordGateRun: %v", err)
	}

	gates, err := st.ListGateRuns(ctx, "dem-001")
	if err != nil || len(gates) != 1 || gates[0].GateName != "test" {
		t.Fatalf("unexpected gates: %+v err=%v", gates, err)
	}

	if err := st.AppendEvent(ctx, &EventRecord{
		DemandID: "dem-001",
		Type:     "demand.phase",
		Phase:    string(PhaseExecuting),
		Message:  "started",
	}); err != nil {
		t.Fatalf("AppendEvent: %v", err)
	}

	// Simulate reopening bitrail after crash/exit: orphaned executing demands must be reconciled.
	n, err := st.ReconcileOrphanedDemands(ctx, "")
	if err != nil || n != 1 {
		t.Fatalf("expected 1 reconciled orphan demand, got n=%d err=%v", n, err)
	}
	reconciled, err := st.GetDemand(ctx, "dem-001")
	if err != nil || reconciled.Phase != PhaseCancelled {
		t.Fatalf("expected reconciled demand in cancelled phase, got %+v err=%v", reconciled, err)
	}

	// DeleteDemand removes the demand and cascades sessions/gate_runs.
	if removed, err := st.DeleteDemand(ctx, "missing"); err != nil || removed {
		t.Fatalf("expected missing demand delete to return (false, nil), got (%v, %v)", removed, err)
	}
	if removed, err := st.DeleteDemand(ctx, "dem-001"); err != nil || !removed {
		t.Fatalf("expected dem-001 delete to return (true, nil), got (%v, %v)", removed, err)
	}
	if _, err := st.GetDemand(ctx, "dem-001"); err == nil {
		t.Fatalf("expected dem-001 to be deleted")
	}
	if gatesAfter, err := st.ListGateRuns(ctx, "dem-001"); err != nil || len(gatesAfter) != 0 {
		t.Fatalf("expected cascaded gate runs to be empty, got %+v err=%v", gatesAfter, err)
	}
}
