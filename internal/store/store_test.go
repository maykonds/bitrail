package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSlugify(t *testing.T) {
	cases := []struct {
		prompt string
		want   string
	}{
		{"@api Ajustar webhook de pagamento!", "ajustar-webhook-de-pagamento"},
		{"@proj-a @proj_b   ", "demand"},
		{"Fix bug in user@example.com parser", "fix-bug-in-user-example-com-parser"},
		{"@app " + "abcdefghijklmnopqrstuvwxyz0123456789extra-long-slug", "abcdefghijklmnopqrstuvwxyz0123456789extr"},
	}

	for _, tc := range cases {
		if got := Slugify(tc.prompt); got != tc.want {
			t.Errorf("Slugify(%q) = %q, want %q", tc.prompt, got, tc.want)
		}
	}
}

func TestStoreCreateListAndArtifacts(t *testing.T) {
	tmp := t.TempDir()
	st := New(tmp)

	baseTime := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	tick := 0
	st.now = func() time.Time {
		tick++
		return baseTime.Add(time.Duration(tick) * time.Second)
	}

	m1, err := st.CreateRun("@api primeiro ajuste", []string{"api"}, "claude", "opus", "sonnet")
	if err != nil {
		t.Fatalf("CreateRun 1: %v", err)
	}
	if m1.RunID != "2026-11-28_01-primeiro-ajuste" {
		t.Fatalf("unexpected runID 1: %s", m1.RunID)
	}

	m2, err := st.CreateRun("@api segundo ajuste", []string{"api"}, "claude", "opus", "sonnet")
	if err != nil {
		t.Fatalf("CreateRun 2: %v", err)
	}
	if m2.RunID != "2026-11-28_02-segundo-ajuste" {
		t.Fatalf("unexpected runID 2: %s", m2.RunID)
	}

	// Update m1 so its UpdatedAt becomes newer than m2.
	m1.State = StateDiscovery
	if err := st.SaveMeta(m1); err != nil {
		t.Fatalf("SaveMeta m1: %v", err)
	}

	runs, err := st.ListRuns()
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("expected 2 runs, got %d", len(runs))
	}
	if runs[0].RunID != m1.RunID || runs[1].RunID != m2.RunID {
		t.Fatalf("expected ordering [%s, %s], got [%s, %s]", m1.RunID, m2.RunID, runs[0].RunID, runs[1].RunID)
	}

	if err := st.WriteArtifact(m1.RunID, "01-context.md", []byte("# DEMANDA\n")); err != nil {
		t.Fatalf("WriteArtifact: %v", err)
	}
	data, err := st.ReadArtifact(m1.RunID, "01-context.md")
	if err != nil {
		t.Fatalf("ReadArtifact: %v", err)
	}
	if string(data) != "# DEMANDA\n" {
		t.Fatalf("unexpected artifact content: %q", string(data))
	}

	// Reject path traversal.
	if err := st.WriteArtifact(m1.RunID, "../escape.txt", []byte("bad")); err == nil {
		t.Fatal("expected error for path traversal in artifact filename")
	}
	if _, err := st.LoadMeta("../escape"); err == nil {
		t.Fatal("expected error for path traversal in runID")
	}
}

func TestWriteFileAtomicConcurrent(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "atomic.txt")

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			payload := []byte(fmt.Sprintf("writer-%d\n", id))
			_ = WriteFileAtomic(target, payload, 0o644)
		}(i)
	}
	wg.Wait()

	if err := WriteFileAtomic(target, []byte("final\n"), 0o644); err != nil {
		t.Fatalf("final WriteFileAtomic: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "final\n" {
		t.Fatalf("expected final content, got %q", string(got))
	}
}

func TestReadArtifactTailAndStat(t *testing.T) {
	s := New(t.TempDir())
	meta, err := s.CreateRun("@demo tail", []string{"demo"}, "a", "o", "e")
	if err != nil {
		t.Fatal(err)
	}
	var content []byte
	for i := 0; i < 1000; i++ {
		content = append(content, []byte(fmt.Sprintf("line %04d\n", i))...)
	}
	if err := s.WriteArtifact(meta.RunID, "run.log", content); err != nil {
		t.Fatal(err)
	}
	tail, err := s.ReadArtifactTail(meta.RunID, "run.log", 105)
	if err != nil {
		t.Fatal(err)
	}
	if string(tail) != "line 0990\nline 0991\nline 0992\nline 0993\nline 0994\nline 0995\nline 0996\nline 0997\nline 0998\nline 0999\n" {
		t.Fatalf("tail must start at a line boundary, got %q", tail)
	}
	full, _ := s.ReadArtifactTail(meta.RunID, "run.log", 1<<20)
	if len(full) != len(content) {
		t.Fatal("small files must be read whole")
	}
	info, err := s.StatArtifact(meta.RunID, "run.log")
	if err != nil || info.Size() != int64(len(content)) {
		t.Fatalf("stat: %v %v", info, err)
	}
	if _, err := s.StatArtifact(meta.RunID, "../x"); err == nil {
		t.Fatal("stat must validate the artifact name")
	}
}

func TestCreateFollowupRunLinksParent(t *testing.T) {
	st := New(t.TempDir())
	parent, err := st.CreateRun("@demo corrigir login", []string{"demo"}, "claude", "o", "e")
	if err != nil {
		t.Fatal(err)
	}
	if got := RunSlug(parent.RunID); got != "corrigir-login" {
		t.Fatalf("RunSlug(%q) = %q", parent.RunID, got)
	}
	fu, err := st.CreateFollowupRun("ainda falha com senha vazia", []string{"demo"}, "claude", "o", "e", FollowupLink{ParentRunID: parent.RunID, ChainRootID: parent.RunID, Seq: 2, ParentSlug: RunSlug(parent.RunID)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(fu.RunID, "-corrigir-login-fu2") || !fu.IsFollowup() || fu.ParentRunID != parent.RunID || fu.FollowupSeq != 2 {
		t.Fatalf("follow-up meta = %+v", fu)
	}
	loaded, err := st.LoadMeta(fu.RunID)
	if err != nil || loaded.ChainRootID != parent.RunID || loaded.Prompt != "ainda falha com senha vazia" {
		t.Fatalf("persisted meta = %+v (%v)", loaded, err)
	}
	if _, err := st.CreateFollowupRun("x", nil, "", "", "", FollowupLink{}); err == nil {
		t.Fatal("follow-up without parent must fail")
	}
}
