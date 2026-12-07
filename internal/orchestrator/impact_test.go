package orchestrator

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/preflight"
	"bitrail/internal/store"
)

// coupleRepo commits app.go together with hooks/side_effect.go three times (hidden coupling)
// and adds an area that owns app.go.
func coupleRepo(t *testing.T, repo string) {
	t.Helper()
	for _, v := range []string{"a", "b", "c"} {
		writeApp(t, repo, "v1"+v)
		_ = os.MkdirAll(filepath.Join(repo, "hooks"), 0o755)
		_ = os.WriteFile(filepath.Join(repo, "hooks", "side_effect.go"), []byte("package hooks\n// "+v+"\n"), 0o644)
		mustGit(t, repo, "add", "-A")
		mustGit(t, repo, "commit", "-q", "-m", "fix: hello "+v)
	}
	area := preflight.RenderArea([]string{"app.go"}, "# Área: core\n\n## Armadilhas\n- **Gatilho:** Hello() → **Efeito:** hook de auditoria → **Verificar:** go test ./...")
	_ = os.MkdirAll(filepath.Join(repo, ".bitrail", "areas"), 0o755)
	_ = os.WriteFile(filepath.Join(repo, ".bitrail", "areas", "core.md"), []byte(area), 0o644)
	_ = os.WriteFile(filepath.Join(repo, ".bitrail", "areas", "billing.md"), []byte(preflight.RenderArea([]string{"billing/**"}, "# Área: billing\n\n## Armadilhas\n- NÃO DEVE CARREGAR")), 0o644)
	mustGit(t, repo, "add", "-A")
	mustGit(t, repo, "commit", "-q", "-m", "docs: areas")
}

func TestImpactMapFeedsDiscoveryAreasAndCritic(t *testing.T) {
	router := &phaseRouter{t: t, runID: newRunIDBox()}
	router.execute = func(req agents.Request) { writeApp(t, req.WorkDir, "v2") }
	runner := &fakeRunner{handler: router.handle}
	eng, st, _, repo := setupTestEnv(t, runner, &fakeCheckRunner{})
	coupleRepo(t, repo)

	sess, err := eng.Start(context.Background(), StartOptions{Prompt: "@demo mudar o retorno de `Hello` em app.go"})
	if err != nil {
		t.Fatal(err)
	}
	router.runID.Set(sess.RunID())
	if res := drive(t, sess, "commit_only"); res.FinalState != store.StateDone {
		t.Fatalf("state=%s err=%v", res.FinalState, res.Err)
	}

	var discovery, critic string
	for _, c := range runner.Calls() {
		switch {
		case strings.Contains(c.Req.Prompt, "# Fase: Discovery"):
			discovery = c.Req.Prompt
		case strings.Contains(c.Req.Prompt, "# Fase: Blind Critic"):
			critic = c.Req.Prompt
		}
	}
	for _, want := range []string{"# MAPA DE IMPACTO", "hooks/side_effect.go", "Memória por Área", "hook de auditoria"} {
		if !strings.Contains(discovery, want) {
			t.Fatalf("discovery prompt missing %q", want)
		}
	}
	if strings.Contains(discovery, "NÃO DEVE CARREGAR") {
		t.Fatalf("unmatched area leaked into the context")
	}
	if !strings.Contains(critic, "CHECKLIST DE IMPACTO") || !strings.Contains(critic, "`hooks/side_effect.go` muda junto") {
		t.Fatalf("critic prompt lacks the co-change checklist:\n%s", critic[strings.LastIndex(critic, "---"):])
	}

	raw, err := st.ReadArtifact(sess.RunID(), impactJSONArtifact)
	if err != nil {
		t.Fatalf("01-impact.json: %v", err)
	}
	var rep preflight.ImpactReport
	_ = json.Unmarshal(raw, &rep)
	if len(rep.Projects) != 1 || strings.Join(rep.Projects[0].Areas, ",") != "core" || len(rep.Projects[0].CoChange) == 0 {
		t.Fatalf("impact report = %+v", rep)
	}
}

func TestImpactDisabledKeepsPlainContext(t *testing.T) {
	router := &phaseRouter{t: t, runID: newRunIDBox()}
	router.execute = func(req agents.Request) { writeApp(t, req.WorkDir, "v2") }
	runner := &fakeRunner{handler: router.handle}
	eng, st, _, repo := setupTestEnv(t, runner, &fakeCheckRunner{})
	coupleRepo(t, repo)
	eng.deps.Config.Guardrails.Impact.Disabled = true

	sess, _ := eng.Start(context.Background(), StartOptions{Prompt: "@demo mudar app.go"})
	router.runID.Set(sess.RunID())
	if res := drive(t, sess, "commit_only"); res.FinalState != store.StateDone {
		t.Fatalf("state=%s err=%v", res.FinalState, res.Err)
	}
	if _, err := st.ReadArtifact(sess.RunID(), impactJSONArtifact); err == nil {
		t.Fatal("01-impact.json must not exist when guardrails.impact.disabled")
	}
	for _, c := range runner.Calls() {
		if strings.Contains(c.Req.Prompt, "\n# MAPA DE IMPACTO") || strings.Contains(c.Req.Prompt, "\n# CHECKLIST DE IMPACTO") {
			t.Fatal("impact leaked into prompts while disabled")
		}
	}
}

func TestFollowupBugBecomesAreaLandmine(t *testing.T) {
	router := &phaseRouter{t: t, runID: newRunIDBox()}
	router.execute = func(req agents.Request) { writeApp(t, req.WorkDir, "v2") }
	eng, st, _, repo := setupTestEnv(t, &fakeRunner{handler: router.handle}, &fakeCheckRunner{})
	coupleRepo(t, repo)

	sess, _ := eng.Start(context.Background(), StartOptions{Prompt: "@demo hello v2"})
	router.runID.Set(sess.RunID())
	if res := drive(t, sess, "commit_only"); res.FinalState != store.StateDone {
		t.Fatalf("parent: %s %v", res.FinalState, res.Err)
	}
	var del contracts.DeliveryReport
	raw, _ := st.ReadArtifact(sess.RunID(), "09-delivery.json")
	_ = json.Unmarshal(raw, &del)

	fuID := newRunIDBox()
	router.triage = bugTriage(fuID.Get)
	router.execute = func(req agents.Request) { writeApp(t, req.WorkDir, "v3") }
	fu, err := eng.StartFollowup(context.Background(), StartFollowupOptions{ParentRunID: sess.RunID(), Feedback: "v3"})
	if err != nil {
		t.Fatal(err)
	}
	fuID.Set(fu.RunID())
	if res := drive(t, fu, "commit_only"); res.FinalState != store.StateDone {
		t.Fatalf("follow-up: %s %v", res.FinalState, res.Err)
	}
	area := gitOut(t, repo, "show", del.Repositories[0].Branch+":.bitrail/areas/core.md")
	if !strings.Contains(area, "Hello deve retornar v3") || !strings.Contains(area, "literal antigo em app.go") || !strings.HasPrefix(area, "---\npaths:") {
		t.Fatalf("landmine not recorded in core area:\n%s", area)
	}
	if strings.Count(area, "## Armadilhas") != 1 {
		t.Fatalf("landmine must go inside the existing section:\n%s", area)
	}
}

func TestMapAreaWritesAreaWithOperatorGlobs(t *testing.T) {
	var prompt string
	runner := &fakeRunner{handler: func(_ int, req agents.Request) (string, error) {
		prompt = req.Prompt
		return wrapJSON(t, "", contracts.AreaMapReport{SchemaVersion: 1, Project: "x", Area: "y", Paths: []string{"ignored/**"},
			Content: "# Área: core\n\n## Armadilhas\n- **Gatilho:** app.go → **Efeito:** hook → **Verificar:** go test"}), nil
	}}
	_, _, home, repo := setupTestEnv(t, runner, &fakeCheckRunner{})
	coupleRepo(t, repo)
	cfg, _ := config.LoadConfig(filepath.Join(home, "config.yaml"))
	pf := &config.ProjectsFile{SchemaVersion: 1, Projects: map[string]config.ProjectConfig{"demo": {Path: repo, Stack: "go", DefaultBranch: "main"}}}
	deps := Dependencies{Config: cfg, ProjectsFile: pf, HomeDir: home, SkillsDir: filepath.Join(home, "skills"), Runner: runner}

	if _, err := MapArea(context.Background(), deps, MapAreaOptions{ProjectID: "@demo", Area: "Bad Name", Paths: []string{"app.go"}}); err == nil {
		t.Fatal("invalid area name must fail")
	}
	res, err := MapArea(context.Background(), deps, MapAreaOptions{ProjectID: "@demo", Area: "hello", Paths: []string{"app.go", "hooks/**"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "`hooks/side_effect.go`") || !strings.Contains(prompt, "MAPA DE IMPACTO") {
		t.Fatalf("map prompt lacks area files / impact map")
	}
	data, _ := os.ReadFile(filepath.Join(repo, ".bitrail", "areas", "hello.md"))
	globs, body, perr := preflight.ParseArea(string(data))
	if perr != nil || strings.Join(globs, ",") != "app.go,hooks/**" || !strings.Contains(body, "## Armadilhas") || res.Skipped {
		t.Fatalf("area file = %q (%v)", data, perr)
	}
	again, err := MapArea(context.Background(), deps, MapAreaOptions{ProjectID: "demo", Area: "hello", Paths: []string{"app.go"}})
	if err != nil || !again.Skipped {
		t.Fatalf("existing area must be skipped without --force: %+v %v", again, err)
	}
}

func TestAreaMemoryUpdatesAndBudget(t *testing.T) {
	dir := t.TempDir()
	upd := contracts.MemoryUpdate{Project: "demo", File: ".bitrail/areas/pedidos.md", Action: "append_landmine", Content: "- **Gatilho:** a → **Efeito:** b → **Verificar:** c"}
	if err := applyMemoryUpdate(dir, "run1", upd); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".bitrail", "areas", "pedidos.md")); err == nil {
		t.Fatal("area without paths must not be created")
	}
	upd.Paths = []string{"app/Pedido*"}
	if err := applyMemoryUpdate(dir, "run1", upd); err != nil {
		t.Fatal(err)
	}
	upd.Content = "- segunda"
	_ = applyMemoryUpdate(dir, "run2", upd)
	data, _ := os.ReadFile(filepath.Join(dir, ".bitrail", "areas", "pedidos.md"))
	doc := string(data)
	if !strings.HasPrefix(doc, "---\npaths:\n  - \"app/Pedido*\"") || strings.Count(doc, "## Armadilhas") != 1 ||
		strings.Index(doc, "Gatilho:** a") > strings.Index(doc, "- segunda") {
		t.Fatalf("area doc:\n%s", doc)
	}

	long := strings.Repeat("- x\n", 130)
	_ = os.WriteFile(filepath.Join(dir, ".bitrail", "areas", "big.md"), []byte(long), 0o644)
	v := CheckMemoryBudgets("demo", dir, config.MemoryBudgetsConfig{})
	if len(v) != 1 || v[0].File != ".bitrail/areas/big.md" || v[0].MaxLines != config.DefaultAreaMDMaxLines {
		t.Fatalf("violations = %+v", v)
	}
	if _, rel, ok := contracts.SplitCompactionKey("@demo/.bitrail/areas/big.md"); !ok || rel != ".bitrail/areas/big.md" {
		t.Fatal("area files must be compactable")
	}
	bad := contracts.ConsolidationReport{SchemaVersion: 1, RunID: "r", MemoryUpdates: []contracts.MemoryUpdate{{Project: "p", File: ".bitrail/areas/x.md", Action: "append_adr"}}}
	if bad.Validate() == nil {
		t.Fatal("append_adr is not valid for area files")
	}
}
