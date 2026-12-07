package preflight

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE=2026-11-20T10:00:00Z", "GIT_COMMITTER_DATE=2026-11-20T10:00:00Z")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func commitFiles(t *testing.T, dir, msg string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-q", "-m", msg)
}

// legacyRepo: billing.go is silently coupled to hooks/invoice_hook.go (3 joint commits) and
// CalcCommission is referenced from report/report.go, which the demand never mentions.
func legacyRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitT(t, dir, "init", "-q", "-b", "main")
	gitT(t, dir, "config", "user.email", "t@t")
	gitT(t, dir, "config", "user.name", "t")
	commitFiles(t, dir, "init", map[string]string{
		"billing.go":            "package app\n\nfunc CalcCommission() int { return 1 }\n",
		"billing_test.go":       "package app\n",
		"hooks/invoice_hook.go": "package hooks\n// v0\n",
		"report/report.go":      "package report\n\nvar x = CalcCommission()\n",
		"README.md":             "readme\n",
	})
	for i, v := range []string{"v1", "v2", "v3"} {
		commitFiles(t, dir, "fix: commission round "+v, map[string]string{
			"billing.go":            "package app\n\nfunc CalcCommission() int { return " + string(rune('2'+i)) + " }\n",
			"hooks/invoice_hook.go": "package hooks\n// " + v + "\n",
		})
	}
	commitFiles(t, dir, "docs", map[string]string{"README.md": "readme 2\n"})
	return dir
}

func TestComputeImpactFindsHiddenCouplingAndCallers(t *testing.T) {
	repo := legacyRepo(t)
	cache := t.TempDir()
	opts := ImpactOptions{CacheDir: cache, Now: func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }}
	in := ImpactInput{Project: "demo", RepoDir: repo, Prompt: "@demo ajustar o arredondamento de `CalcCommission` em billing.go"}

	pi := ComputeImpact(context.Background(), in, opts)
	if pi.TimedOut || pi.Head == "" {
		t.Fatalf("unexpected: %+v", pi)
	}
	if len(pi.Seeds) == 0 || pi.Seeds[0].Path != "billing.go" || pi.Seeds[0].Reason != "path_mention" {
		t.Fatalf("seeds = %+v", pi.Seeds)
	}
	var sawCaller bool
	for _, c := range pi.Callers {
		if c.Path == "report/report.go" && c.Symbol == "CalcCommission" && c.Line == 3 {
			sawCaller = true
		}
	}
	if !sawCaller {
		t.Fatalf("hidden caller not found: %+v", pi.Callers)
	}
	var coupled *CoChange
	for i := range pi.CoChange {
		if pi.CoChange[i].Seed == "billing.go" && pi.CoChange[i].Path == "hooks/invoice_hook.go" {
			coupled = &pi.CoChange[i]
		}
	}
	if coupled == nil || coupled.Support != 4 { // init + 3 joint fixes
		t.Fatalf("co-change billing.go<->invoice_hook.go not found: %+v", pi.CoChange)
	}
	cov := map[string]string{}
	for _, c := range pi.Coverage {
		cov[c.Path] = c.Test
	}
	if cov["billing.go"] != "billing_test.go" || cov["hooks/invoice_hook.go"] != "" {
		t.Fatalf("coverage = %+v", pi.Coverage)
	}
	if len(pi.Hotspots) == 0 || pi.Hotspots[0].FixCommits != 3 {
		t.Fatalf("hotspots = %+v", pi.Hotspots)
	}
	if missing := pi.MissingCoChanges([]string{"billing.go"}); len(missing) == 0 || missing[0].Path != "hooks/invoice_hook.go" {
		t.Fatalf("missing co-changes = %+v", missing)
	}

	// Cache: same HEAD -> hit; new HEAD -> miss.
	if again := ComputeImpact(context.Background(), in, opts); !again.CacheHit {
		t.Fatalf("second run must hit the cache")
	}
	commitFiles(t, repo, "chore", map[string]string{"README.md": "3\n"})
	if after := ComputeImpact(context.Background(), in, opts); after.CacheHit {
		t.Fatalf("new HEAD must invalidate the cache")
	}

	md := (&ImpactReport{SchemaVersion: 1, Projects: []ProjectImpact{pi}}).Markdown()
	for _, want := range []string{"hooks/invoice_hook.go", "report/report.go:3", "Sem teste por convenção"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}
}

func TestComputeImpactPlainWordsDoNotSeed(t *testing.T) {
	repo := legacyRepo(t)
	pi := ComputeImpact(context.Background(), ImpactInput{Project: "demo", RepoDir: repo, Prompt: "@demo melhorar o relatório de comissão"}, ImpactOptions{})
	if len(pi.Seeds) != 0 || len(pi.Notes) == 0 {
		t.Fatalf("plain prose must not seed: %+v", pi)
	}
}

func TestComputeImpactTimeoutIsPartialNotFatal(t *testing.T) {
	repo := legacyRepo(t)
	pi := ComputeImpact(context.Background(), ImpactInput{Project: "demo", RepoDir: repo, Prompt: "billing.go"}, ImpactOptions{Timeout: time.Nanosecond})
	if !pi.TimedOut {
		t.Fatalf("expected timed out partial map: %+v", pi)
	}
}

func TestExtractMentions(t *testing.T) {
	paths, syms := extractMentions("@api corrigir app/Http/PedidoController.php e `Pedido.recalcular()`; ver calc_total e userId, não o Relatório")
	if strings.Join(paths, ",") != "app/Http/PedidoController.php" {
		t.Fatalf("paths = %v", paths)
	}
	if strings.Join(syms, ",") != "Pedido,recalcular,calc_total,userId" {
		t.Fatalf("symbols = %v", syms)
	}
}

func TestParseAndMatchAreas(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, ".bitrail", "areas")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "billing.md"), []byte(RenderArea([]string{"billing*.go", "hooks/**"}, "# Área: billing\n\n## Armadilhas\n- x\n")), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "auth.md"), []byte("---\npaths: [\"auth/**\"]\n---\n# auth\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "no-globs.md"), []byte("# sem frontmatter\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "Bad_Name.md"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "broken.md"), []byte("---\npaths: [\n"), 0o644)

	areas, warns := LoadAreas(repo)
	if len(areas) != 3 || len(warns) != 2 {
		t.Fatalf("areas=%d warns=%v", len(areas), warns)
	}
	m := MatchAreas(areas, []string{"report/x.go", "hooks/invoice_hook.go", "auth/login.go", "billing.go"}, 0)
	if len(m) != 2 || m[0].Area.Name != "billing" || m[0].MatchedFile != "hooks/invoice_hook.go" || m[1].Area.Name != "auth" {
		t.Fatalf("matches = %+v", m)
	}
	if one := MatchAreas(areas, []string{"billing.go", "auth/a.go"}, 1); len(one) != 1 {
		t.Fatalf("max not enforced: %+v", one)
	}
	globs, body, err := ParseArea(RenderArea([]string{"a/**"}, "body"))
	if err != nil || len(globs) != 1 || globs[0] != "a/**" || body != "body" {
		t.Fatalf("round trip = %v %q %v", globs, body, err)
	}
}
