package orchestrator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"bitrail/internal/agents"
	"bitrail/internal/contracts"
	"bitrail/internal/store"
)

// phaseRouter answers fake agent calls by phase (skill header / mode) instead of call index.
type phaseRouter struct {
	mu       sync.Mutex
	t        *testing.T
	runID    *runIDBox
	triage   func(req agents.Request) contracts.DeltaSpec
	execute  func(req agents.Request)
	phaseLog []string
}

func (p *phaseRouter) handle(_ int, req agents.Request) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case strings.Contains(req.Prompt, "# Fase: Triage"):
		p.phaseLog = append(p.phaseLog, "triage")
		d := p.triage(req)
		return wrapJSON(p.t, "", d), nil
	case req.Mode == agents.ModeExecute:
		p.phaseLog = append(p.phaseLog, "execute")
		p.execute(req)
		return "done", nil
	case strings.Contains(req.Prompt, "# Fase: Blind Critic"):
		p.phaseLog = append(p.phaseLog, "critic")
		return wrapJSON(p.t, "", contracts.ReviewReport{SchemaVersion: 1, Pass: 1, Verdict: "approve"}), nil
	case strings.Contains(req.Prompt, "# Fase: Discovery"):
		p.phaseLog = append(p.phaseLog, "discovery")
		return wrapJSON(p.t, "ok", contracts.QuestionsReport{SchemaVersion: 1, RunID: p.runID.Get(), Status: "ready_for_spec", AffectedProjects: []string{"demo"}, Questions: []contracts.Question{}}), nil
	case strings.Contains(req.Prompt, "# Fase: Spec"):
		p.phaseLog = append(p.phaseLog, "spec")
		return wrapJSON(p.t, "", sampleSpec(p.runID.Get())), nil
	case strings.Contains(req.Prompt, "# Fase: Consolidate"):
		p.phaseLog = append(p.phaseLog, "consolidate")
		return wrapJSON(p.t, "", contracts.ConsolidationReport{SchemaVersion: 1, RunID: p.runID.Get()}), nil
	}
	return "", fmt.Errorf("unexpected agent call: %.80q", req.Prompt)
}

func (p *phaseRouter) phases() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.phaseLog...)
}

func writeApp(t *testing.T, dir, version string) {
	t.Helper()
	src := fmt.Sprintf("package app\n\nfunc Hello() string { return %q }\n", version)
	if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte(src), 0o644); err != nil {
		t.Fatalf("write app.go: %v", err)
	}
}

// drive answers every checkpoint (approve spec / given delivery strategy) and returns the result.
func drive(t *testing.T, sess *RunSession, strategy string) Result {
	t.Helper()
	for ev := range sess.Events() {
		if ev.Type != EventAwaitingHuman {
			continue
		}
		switch ev.State {
		case store.StateAwaitingSpecApproval:
			_ = sess.SubmitSpecDecision(SpecDecision{Action: "approve"})
		case store.StateAwaitingDeliveryApproval:
			_ = sess.SubmitDeliveryDecision(DeliveryDecision{Strategy: strategy})
		}
	}
	return <-sess.Done()
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// hashDir fingerprints every file of a run dir (the parent must stay byte-identical).
func hashDir(t *testing.T, dir string) string {
	t.Helper()
	var names []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, p)
		}
		return nil
	})
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		data, _ := os.ReadFile(n)
		h.Write([]byte(n))
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

type followupEnv struct {
	eng      *Engine
	st       *store.Store
	repo     string
	router   *phaseRouter
	parentID string
	branch   string
}

// deliverParent runs a regular demand to DONE with commit_only (Hello() -> "v2").
func deliverParent(t *testing.T) *followupEnv {
	t.Helper()
	router := &phaseRouter{t: t, runID: newRunIDBox()}
	router.execute = func(req agents.Request) { writeApp(t, req.WorkDir, "v2") }
	runner := &fakeRunner{handler: router.handle}
	eng, st, _, repo := setupTestEnv(t, runner, &fakeCheckRunner{})

	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo hello v2"})
	if err != nil {
		t.Fatalf("Start parent: %v", err)
	}
	router.runID.Set(sess.RunID())
	if res := drive(t, sess, "commit_only"); res.Err != nil || res.FinalState != store.StateDone {
		t.Fatalf("parent: state=%s err=%v", res.FinalState, res.Err)
	}
	var del contracts.DeliveryReport
	raw, err := st.ReadArtifact(sess.RunID(), "09-delivery.json")
	if err != nil || json.Unmarshal(raw, &del) != nil || len(del.Repositories) != 1 {
		t.Fatalf("parent delivery: %v %s", err, raw)
	}
	return &followupEnv{eng: eng, st: st, repo: repo, router: router, parentID: sess.RunID(), branch: del.Repositories[0].Branch}
}

func bugTriage(runID func() string, extra ...contracts.DeltaItem) func(req agents.Request) contracts.DeltaSpec {
	return func(req agents.Request) contracts.DeltaSpec {
		items := []contracts.DeltaItem{{
			ID: "F1", Kind: contracts.DeltaKindBug, Project: "demo",
			Summary:             "Hello deve retornar v3",
			RootCauseHypothesis: "literal antigo em app.go",
			Files:               []contracts.FileChange{{Path: "app.go", Action: "modify", Intent: "retornar v3"}},
			Verify:              []string{"go test ./..."},
			Evidence:            "app.go:3",
		}}
		return contracts.DeltaSpec{SchemaVersion: 1, RunID: runID(), Summary: "corrigir retorno", Items: append(items, extra...), Questions: []string{}}
	}
}

func TestFollowupUpdatesDeliveredBranchOnly(t *testing.T) {
	env := deliverParent(t)
	parentTip := gitOut(t, env.repo, "rev-parse", env.branch)
	parentHash := hashDir(t, env.st.RunDir(env.parentID))

	fuID := newRunIDBox()
	env.router.triage = bugTriage(fuID.Get, contracts.DeltaItem{ID: "F2", Kind: contracts.DeltaKindNewScope, Summary: "adicionar Bye()"})
	var executedAt string
	env.router.execute = func(req agents.Request) {
		executedAt = gitOut(t, req.WorkDir, "rev-parse", "HEAD")
		if !strings.Contains(req.Prompt, "[F1]") || strings.Contains(req.Prompt, "# Fase: Discovery") {
			t.Errorf("executor prompt must carry only the follow-up items")
		}
		writeApp(t, req.WorkDir, "v3")
	}
	before := len(env.router.phases())

	sess, err := env.eng.StartFollowup(context.Background(), StartFollowupOptions{ParentRunID: env.parentID, Feedback: "Ao testar, Hello() ainda precisa retornar v3"})
	if err != nil {
		t.Fatalf("StartFollowup: %v", err)
	}
	fuID.Set(sess.RunID())
	res := drive(t, sess, "commit_only")
	if res.Err != nil || res.FinalState != store.StateDone {
		t.Fatalf("follow-up: state=%s err=%v", res.FinalState, res.Err)
	}

	if got := env.router.phases()[before:]; strings.Join(got, ",") != "triage,execute,critic" {
		t.Fatalf("follow-up phases = %v, want triage,execute,critic (no discovery/spec/consolidate LLM)", got)
	}
	if executedAt != parentTip {
		t.Fatalf("follow-up worktree must start at delivered tip %s, got %s", parentTip, executedAt)
	}
	meta, _ := env.st.LoadMeta(sess.RunID())
	if !meta.IsFollowup() || meta.ParentRunID != env.parentID || meta.ChainRootID != env.parentID || meta.FollowupSeq != 1 {
		t.Fatalf("follow-up meta = %+v", meta)
	}
	if !strings.HasSuffix(meta.RunID, "-fu1") {
		t.Fatalf("follow-up id %q must end with -fu1", meta.RunID)
	}

	var sp contracts.Spec
	raw, _ := env.st.ReadArtifact(sess.RunID(), "05-spec.json")
	_ = json.Unmarshal(raw, &sp)
	if sp.CommitType != "fix" || len(sp.ChangePlan) != 1 || len(sp.NonGoals) != 1 || !strings.Contains(sp.NonGoals[0], "F2") {
		t.Fatalf("synthetic spec = %+v", sp)
	}

	// Same branch, fast-forward on top of the parent delivery.
	if gitOut(t, env.repo, "merge-base", "--is-ancestor", parentTip, env.branch) != "" {
		t.Fatalf("unexpected output")
	}
	if tip := gitOut(t, env.repo, "rev-parse", env.branch); tip == parentTip {
		t.Fatalf("branch %s did not advance", env.branch)
	}
	if got := gitOut(t, env.repo, "show", env.branch+":app.go"); !strings.Contains(got, `"v3"`) {
		t.Fatalf("branch app.go = %s", got)
	}
	if hashDir(t, env.st.RunDir(env.parentID)) != parentHash {
		t.Fatalf("parent run artifacts changed")
	}
	if out := gitOut(t, env.repo, "worktree", "list"); strings.Count(out, "\n") != 0 {
		t.Fatalf("follow-up worktrees left behind:\n%s", out)
	}
}

func TestFollowupNewBranchAfterParentMerged(t *testing.T) {
	env := deliverParent(t)
	mustGit(t, env.repo, "merge", "--no-ff", "-m", "merge parent", env.branch)
	mainTip := gitOut(t, env.repo, "rev-parse", "main")

	fuID := newRunIDBox()
	env.router.triage = bugTriage(fuID.Get)
	env.router.execute = func(req agents.Request) { writeApp(t, req.WorkDir, "v3") }
	sess, err := env.eng.StartFollowup(context.Background(), StartFollowupOptions{ParentRunID: env.parentID, Feedback: "retornar v3"})
	if err != nil {
		t.Fatalf("StartFollowup: %v", err)
	}
	fuID.Set(sess.RunID())

	var base contracts.FollowupBase
	raw, _ := env.st.ReadArtifact(sess.RunID(), followupBaseArtifact)
	_ = json.Unmarshal(raw, &base)
	if r := base.Repo("demo"); r == nil || r.Mode != contracts.FollowupNewBranch || r.BaseSHA != mainTip {
		t.Fatalf("base = %+v, want new_branch at %s", base.Repos, mainTip)
	}
	if res := drive(t, sess, "commit_only"); res.Err != nil || res.FinalState != store.StateDone {
		t.Fatalf("follow-up: state=%s err=%v", res.FinalState, res.Err)
	}
	var del contracts.DeliveryReport
	raw, _ = env.st.ReadArtifact(sess.RunID(), "09-delivery.json")
	_ = json.Unmarshal(raw, &del)
	if b := del.Repositories[0].Branch; b == env.branch || !strings.Contains(b, "-fu1") {
		t.Fatalf("new_branch delivery used branch %q", b)
	}
}

func TestFollowupAbortsWhenBranchMovedBeforeDelivery(t *testing.T) {
	env := deliverParent(t)
	fuID := newRunIDBox()
	env.router.triage = bugTriage(fuID.Get)
	env.router.execute = func(req agents.Request) {
		writeApp(t, req.WorkDir, "v3")
		// Someone moves the delivered branch while the follow-up runs.
		mustGit(t, env.repo, "branch", "-f", env.branch, "main")
	}
	sess, err := env.eng.StartFollowup(context.Background(), StartFollowupOptions{ParentRunID: env.parentID, Feedback: "v3"})
	if err != nil {
		t.Fatalf("StartFollowup: %v", err)
	}
	fuID.Set(sess.RunID())
	res := drive(t, sess, "commit_only")
	if res.FinalState == store.StateDone || res.Err == nil || !strings.Contains(res.Err.Error(), "moved since triage") {
		t.Fatalf("want delivery abort, got state=%s err=%v", res.FinalState, res.Err)
	}
	if tip, main := gitOut(t, env.repo, "rev-parse", env.branch), gitOut(t, env.repo, "rev-parse", "main"); tip != main {
		t.Fatalf("branch received commits despite the guard")
	}
}

func TestFollowupOnlyNewScopeEndsWithoutExecution(t *testing.T) {
	env := deliverParent(t)
	fuID := newRunIDBox()
	env.router.triage = func(req agents.Request) contracts.DeltaSpec {
		return contracts.DeltaSpec{SchemaVersion: 1, RunID: fuID.Get(), Items: []contracts.DeltaItem{{ID: "F1", Kind: contracts.DeltaKindNewScope, Summary: "nova tela"}}, Questions: []string{}}
	}
	before := len(env.router.phases())
	sess, err := env.eng.StartFollowup(context.Background(), StartFollowupOptions{ParentRunID: env.parentID, Feedback: "quero uma tela nova"})
	if err != nil {
		t.Fatalf("StartFollowup: %v", err)
	}
	fuID.Set(sess.RunID())
	if res := drive(t, sess, "commit_only"); res.FinalState != store.StateDone {
		t.Fatalf("state=%s err=%v", res.FinalState, res.Err)
	}
	if got := env.router.phases()[before:]; strings.Join(got, ",") != "triage" {
		t.Fatalf("phases = %v, want only triage", got)
	}
	if out := gitOut(t, env.repo, "worktree", "list"); strings.Count(out, "\n") != 0 {
		t.Fatalf("worktrees left behind:\n%s", out)
	}
}

func TestFollowupRefusals(t *testing.T) {
	env := deliverParent(t)
	ctx := context.Background()

	if _, err := env.eng.StartFollowup(ctx, StartFollowupOptions{ParentRunID: env.parentID}); err == nil {
		t.Fatalf("empty feedback must be refused")
	}
	if _, err := env.eng.StartFollowup(ctx, StartFollowupOptions{ParentRunID: env.parentID, Feedback: "x", Profile: "inspect"}); err == nil {
		t.Fatalf("inspect profile must be refused")
	}

	// Not DONE.
	meta, _ := env.st.LoadMeta(env.parentID)
	meta.State = store.StateEscalated
	_ = env.st.SaveMeta(meta)
	if _, err := env.eng.StartFollowup(ctx, StartFollowupOptions{ParentRunID: env.parentID, Feedback: "x"}); err == nil || !strings.Contains(err.Error(), "DONE") {
		t.Fatalf("non-DONE parent must be refused, got %v", err)
	}
	meta.State = store.StateDone
	_ = env.st.SaveMeta(meta)

	// Branch checked out elsewhere.
	mustGit(t, env.repo, "checkout", "-q", env.branch)
	if _, err := env.eng.StartFollowup(ctx, StartFollowupOptions{ParentRunID: env.parentID, Feedback: "x"}); err == nil || !strings.Contains(err.Error(), "checked out") {
		t.Fatalf("checked-out branch must be refused, got %v", err)
	}
	mustGit(t, env.repo, "checkout", "-q", "main")

	// Chain limit.
	env.eng.deps.Config.Guardrails.MaxFollowupsPerChain = 1
	if _, err := env.st.CreateFollowupRun("old", []string{"demo"}, "claude", "", "", store.FollowupLink{ParentRunID: env.parentID, ChainRootID: env.parentID, Seq: 1, ParentSlug: "x"}); err != nil {
		t.Fatalf("CreateFollowupRun: %v", err)
	}
	runsBefore, _ := env.st.ListRuns()
	if _, err := env.eng.StartFollowup(ctx, StartFollowupOptions{ParentRunID: env.parentID, Feedback: "x"}); err == nil || !strings.Contains(err.Error(), "max_followups_per_chain") {
		t.Fatalf("chain limit must be enforced, got %v", err)
	}
	if runsAfter, _ := env.st.ListRuns(); len(runsAfter) != len(runsBefore) {
		t.Fatalf("refused follow-up must not allocate a run")
	}

	// Discarded parent.
	raw, _ := env.st.ReadArtifact(env.parentID, "09-delivery.json")
	var del contracts.DeliveryReport
	_ = json.Unmarshal(raw, &del)
	del.Strategy = "discard"
	_ = env.st.WriteJSONArtifact(env.parentID, "09-delivery.json", del)
	env.eng.deps.Config.Guardrails.MaxFollowupsPerChain = 5
	if _, err := env.eng.StartFollowup(ctx, StartFollowupOptions{ParentRunID: env.parentID, Feedback: "x"}); err == nil || !strings.Contains(err.Error(), "discarded") {
		t.Fatalf("discarded parent must be refused, got %v", err)
	}
}

func TestFollowupPushedBranchUpdatesRemoteAndRefusesDivergence(t *testing.T) {
	router := &phaseRouter{t: t, runID: newRunIDBox()}
	router.execute = func(req agents.Request) { writeApp(t, req.WorkDir, "v2") }
	eng, st, _, repo := setupTestEnv(t, &fakeRunner{handler: router.handle}, &fakeCheckRunner{})
	remote := filepath.Join(t.TempDir(), "remote.git")
	mustGit(t, filepath.Dir(remote), "init", "-q", "--bare", remote)
	mustGit(t, repo, "remote", "add", "origin", remote)
	mustGit(t, repo, "push", "-q", "origin", "main")

	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo hello v2"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	router.runID.Set(sess.RunID())
	if res := drive(t, sess, "commit_push"); res.FinalState != store.StateDone {
		t.Fatalf("parent: %s %v", res.FinalState, res.Err)
	}
	parentID := sess.RunID()
	var del contracts.DeliveryReport
	raw, _ := st.ReadArtifact(parentID, "09-delivery.json")
	_ = json.Unmarshal(raw, &del)
	branch := del.Repositories[0].Branch

	fuID := newRunIDBox()
	router.triage = bugTriage(fuID.Get)
	router.execute = func(req agents.Request) { writeApp(t, req.WorkDir, "v3") }
	fu, err := eng.StartFollowup(context.Background(), StartFollowupOptions{ParentRunID: parentID, Feedback: "v3"})
	if err != nil {
		t.Fatalf("StartFollowup: %v", err)
	}
	fuID.Set(fu.RunID())
	if res := drive(t, fu, "commit_push"); res.FinalState != store.StateDone {
		t.Fatalf("follow-up: %s %v", res.FinalState, res.Err)
	}
	if got := gitOut(t, remote, "show", branch+":app.go"); !strings.Contains(got, `"v3"`) {
		t.Fatalf("remote branch not updated: %s", got)
	}

	// Someone else pushes to the delivered branch: the next follow-up must refuse to start.
	clone := filepath.Join(t.TempDir(), "clone")
	mustGit(t, filepath.Dir(clone), "clone", "-q", "-b", branch, remote, clone)
	mustGit(t, clone, "-c", "user.email=x@y", "-c", "user.name=x", "commit", "-q", "--allow-empty", "-m", "external")
	mustGit(t, clone, "push", "-q", "origin", branch)
	if _, err := eng.StartFollowup(context.Background(), StartFollowupOptions{ParentRunID: fu.RunID(), Feedback: "mais um ajuste"}); err == nil || !strings.Contains(err.Error(), "diverged") {
		t.Fatalf("diverged remote must be refused, got %v", err)
	}
}
