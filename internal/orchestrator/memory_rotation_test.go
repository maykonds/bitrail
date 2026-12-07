package orchestrator

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpsertSpecsIndexRotatesAtMaxEntries(t *testing.T) {
	workDir := t.TempDir()
	total := MaxSpecsIndexEntries + 5 // 55

	for i := 1; i <= total; i++ {
		runID := fmt.Sprintf("2026-12-07_%02d-run", i)
		entry := fmt.Sprintf("| 2026-12-07 | `%s` | Summary %02d | `file%02d.go` | [spec](%s.md) |", runID, i, i, runID)
		if err := upsertSpecsIndex(workDir, runID, entry); err != nil {
			t.Fatalf("upsertSpecsIndex(%s): %v", runID, err)
		}
	}

	indexBytes, err := os.ReadFile(filepath.Join(workDir, ".bitrail", "specs", "INDEX.md"))
	if err != nil {
		t.Fatalf("read INDEX.md: %v", err)
	}
	_, indexRows := splitSpecsTable(string(indexBytes))
	if len(indexRows) != MaxSpecsIndexEntries {
		t.Fatalf("expected %d rows in INDEX.md, got %d", MaxSpecsIndexEntries, len(indexRows))
	}
	if got := extractRowRunID(indexRows[0]); got != "2026-12-07_06-run" {
		t.Fatalf("expected oldest kept row in INDEX.md to be 2026-12-07_06-run, got %q", got)
	}
	if got := extractRowRunID(indexRows[len(indexRows)-1]); got != "2026-12-07_55-run" {
		t.Fatalf("expected newest row in INDEX.md to be 2026-12-07_55-run, got %q", got)
	}

	archiveBytes, err := os.ReadFile(filepath.Join(workDir, ".bitrail", "specs", "ARCHIVE.md"))
	if err != nil {
		t.Fatalf("read ARCHIVE.md: %v", err)
	}
	archiveText := string(archiveBytes)
	if !strings.HasPrefix(archiveText, "# Arquivo de Specs As-Built\n\n| Data | Run ID |") {
		t.Fatalf("unexpected ARCHIVE.md header:\n%s", archiveText)
	}
	_, archiveRows := splitSpecsTable(archiveText)
	if len(archiveRows) != 5 {
		t.Fatalf("expected 5 oldest rows in ARCHIVE.md, got %d", len(archiveRows))
	}
	for i := 1; i <= 5; i++ {
		wantID := fmt.Sprintf("2026-12-07_%02d-run", i)
		if got := extractRowRunID(archiveRows[i-1]); got != wantID {
			t.Fatalf("ARCHIVE.md row %d = %q, want %q", i-1, got, wantID)
		}
	}

	// Re-inserting an existing runID (both in INDEX.md and in ARCHIVE.md) must be a no-op.
	dupIndexID := "2026-12-07_30-run"
	dupIndexEntry := fmt.Sprintf("| 2026-12-07 | `%s` | Duplicate | `x.go` | [spec](%s.md) |", dupIndexID, dupIndexID)
	if err := upsertSpecsIndex(workDir, dupIndexID, dupIndexEntry); err != nil {
		t.Fatalf("re-insert INDEX runID: %v", err)
	}
	dupArchiveID := "2026-12-07_02-run"
	dupArchiveEntry := fmt.Sprintf("| 2026-12-07 | `%s` | Duplicate | `x.go` | [spec](%s.md) |", dupArchiveID, dupArchiveID)
	if err := upsertSpecsIndex(workDir, dupArchiveID, dupArchiveEntry); err != nil {
		t.Fatalf("re-insert ARCHIVE runID: %v", err)
	}

	indexAfterBytes, err := os.ReadFile(filepath.Join(workDir, ".bitrail", "specs", "INDEX.md"))
	if err != nil {
		t.Fatalf("re-read INDEX.md: %v", err)
	}
	if string(indexAfterBytes) != string(indexBytes) {
		t.Fatal("INDEX.md changed after re-inserting existing runIDs")
	}
	archiveAfterBytes, err := os.ReadFile(filepath.Join(workDir, ".bitrail", "specs", "ARCHIVE.md"))
	if err != nil {
		t.Fatalf("re-read ARCHIVE.md: %v", err)
	}
	if string(archiveAfterBytes) != string(archiveBytes) {
		t.Fatal("ARCHIVE.md changed after re-inserting existing runIDs")
	}
}
