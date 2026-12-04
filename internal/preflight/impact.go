package preflight

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Impact map defaults (M24). Everything is deterministic git plumbing: 0 tokens.
const (
	DefaultImpactTimeout        = 1500 * time.Millisecond
	DefaultImpactHistoryCommits = 500
	DefaultImpactMaxCommitFiles = 50
	DefaultImpactMinSupport     = 3
	DefaultImpactMinConfidence  = 0.3
	DefaultImpactTopK           = 5

	impactMaxSymbols         = 8
	impactMaxSymbolSeedFiles = 5
	impactMaxCallersPerSym   = 15
	impactMaxCallers         = 60
	impactMaxRelevant        = 20
	impactMaxLsFiles         = 50000
	impactHotspotWindow      = 90 * 24 * time.Hour
	impactMaxMarkdownLines   = 150
)

// ImpactOptions tunes ComputeImpact; zero values mean defaults.
type ImpactOptions struct {
	Timeout        time.Duration
	HistoryCommits int
	MaxCommitFiles int
	MinSupport     int
	MinConfidence  float64
	TopK           int
	// CacheDir caches the parsed `git log` per project and HEAD ("" disables the cache).
	CacheDir string
	// Now is injectable for tests (hotspot window).
	Now func() time.Time
}

func (o ImpactOptions) withDefaults() ImpactOptions {
	if o.Timeout <= 0 {
		o.Timeout = DefaultImpactTimeout
	}
	if o.HistoryCommits <= 0 {
		o.HistoryCommits = DefaultImpactHistoryCommits
	}
	if o.MaxCommitFiles <= 0 {
		o.MaxCommitFiles = DefaultImpactMaxCommitFiles
	}
	if o.MinSupport <= 0 {
		o.MinSupport = DefaultImpactMinSupport
	}
	if o.MinConfidence <= 0 {
		o.MinConfidence = DefaultImpactMinConfidence
	}
	if o.TopK <= 0 {
		o.TopK = DefaultImpactTopK
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

// ImpactReport is persisted as 01-impact.json (01-impact.md is its rendering).
type ImpactReport struct {
	SchemaVersion int             `json:"schema_version"`
	RunID         string          `json:"run_id,omitempty"`
	Projects      []ProjectImpact `json:"projects"`
}

// ProjectImpact is the deterministic impact map of one repository.
type ProjectImpact struct {
	Project          string         `json:"project"`
	Head             string         `json:"head"`
	Seeds            []ImpactSeed   `json:"seeds"`
	Symbols          []string       `json:"symbols,omitempty"`
	Callers          []ImpactCaller `json:"callers,omitempty"`
	CallersTruncated bool           `json:"callers_truncated,omitempty"`
	CoChange         []CoChange     `json:"co_change,omitempty"`
	Hotspots         []Hotspot      `json:"hotspots,omitempty"`
	Coverage         []Coverage     `json:"coverage,omitempty"`
	Areas            []string       `json:"areas,omitempty"`
	Notes            []string       `json:"notes,omitempty"`
	TimedOut         bool           `json:"timed_out,omitempty"`
	CacheHit         bool           `json:"cache_hit,omitempty"`
}

// ImpactSeed is a file the demand points at and why.
type ImpactSeed struct {
	Path   string `json:"path"`
	Reason string `json:"reason"` // path_mention | symbol:<name> | changed
}

// ImpactCaller is one reference to a seed symbol.
type ImpactCaller struct {
	Symbol string `json:"symbol"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Text   string `json:"text"`
}

// CoChange is a file that historically changes together with Seed.
type CoChange struct {
	Seed       string  `json:"seed"`
	Path       string  `json:"path"`
	Support    int     `json:"support"`    // commits touching both
	Confidence float64 `json:"confidence"` // support / commits touching seed
}

// Hotspot is recent churn of a relevant file.
type Hotspot struct {
	Path       string `json:"path"`
	Changes90d int    `json:"changes_90d"`
	FixCommits int    `json:"fix_commits"`
}

// Coverage tells whether a relevant file has a conventional test file.
type Coverage struct {
	Path string `json:"path"`
	Test string `json:"test,omitempty"` // "" = no conventional test found
}

// ImpactInput describes one repository to analyze.
type ImpactInput struct {
	Project string
	RepoDir string
	Stack   string
	// Prompt seeds files/symbols from the demand text; ExplicitSeeds (e.g. changed files for
	// the Critic) are added with reason "changed".
	Prompt        string
	ExplicitSeeds []string
}

// ComputeImpact builds the impact map of in within opts.Timeout. It never fails: problems
// become Notes and a deadline yields a partial map with TimedOut set.
func ComputeImpact(parent context.Context, in ImpactInput, opts ImpactOptions) ProjectImpact {
	opts = opts.withDefaults()
	ctx, cancel := context.WithTimeout(parent, opts.Timeout)
	defer cancel()

	pi := ProjectImpact{Project: in.Project}
	finish := func() ProjectImpact {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			pi.TimedOut = true
			pi.Notes = append(pi.Notes, fmt.Sprintf("timeout de %s: mapa parcial", opts.Timeout))
		}
		return pi
	}

	head, err := gitImpact(ctx, in.RepoDir, "rev-parse", "HEAD")
	if err != nil {
		pi.Notes = append(pi.Notes, "sem HEAD git: "+firstLine(err.Error()))
		return finish()
	}
	pi.Head = strings.TrimSpace(head)

	files, err := lsFiles(ctx, in.RepoDir)
	if err != nil {
		pi.Notes = append(pi.Notes, "git ls-files: "+firstLine(err.Error()))
		return finish()
	}
	idx := newFileIndex(files)

	seen := map[string]bool{}
	addSeed := func(p, reason string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		pi.Seeds = append(pi.Seeds, ImpactSeed{Path: p, Reason: reason})
	}
	for _, f := range in.ExplicitSeeds {
		addSeed(normalizeRel(f), "changed") // new (untracked) files included on purpose
	}

	paths, symbols := extractMentions(in.Prompt)
	for _, m := range paths {
		for _, p := range idx.resolve(m) {
			addSeed(p, "path_mention")
		}
	}
	pi.Symbols = symbols
	for _, sym := range symbols {
		if ctx.Err() != nil {
			return finish()
		}
		callers, truncated, hitFiles := grepSymbol(ctx, in.RepoDir, sym)
		if truncated {
			pi.CallersTruncated = true
		}
		for _, c := range callers {
			if len(pi.Callers) >= impactMaxCallers {
				pi.CallersTruncated = true
				break
			}
			pi.Callers = append(pi.Callers, c)
		}
		if len(hitFiles) > 0 && len(hitFiles) <= impactMaxSymbolSeedFiles {
			for _, f := range hitFiles {
				addSeed(f, "symbol:"+sym)
			}
		}
	}

	if len(pi.Seeds) == 0 {
		pi.Notes = append(pi.Notes, "nenhum arquivo ou símbolo do repositório citado na demanda")
		return finish()
	}

	// Also discover external callers of functions/classes declared in seed files when room remains.
	seenSym := make(map[string]bool, len(symbols))
	for _, s := range symbols {
		seenSym[s] = true
	}
	for _, sd := range pi.Seeds {
		if len(pi.Symbols) >= impactMaxSymbols || len(pi.Callers) >= impactMaxCallers || isTestFile(sd.Path) {
			break
		}
		for _, sym := range declaredSymbolsInFile(filepath.Join(in.RepoDir, filepath.FromSlash(sd.Path))) {
			if seenSym[sym] {
				continue
			}
			seenSym[sym] = true
			pi.Symbols = append(pi.Symbols, sym)
			if ctx.Err() != nil {
				return finish()
			}
			callers, truncated, _ := grepSymbol(ctx, in.RepoDir, sym)
			if truncated {
				pi.CallersTruncated = true
			}
			for _, c := range callers {
				if c.Path == sd.Path {
					continue
				}
				if len(pi.Callers) >= impactMaxCallers {
					pi.CallersTruncated = true
					break
				}
				pi.Callers = append(pi.Callers, c)
			}
			if len(pi.Symbols) >= impactMaxSymbols {
				break
			}
		}
	}

	commits, hit, err := loadHistory(ctx, in, pi.Head, opts)
	if err != nil {
		pi.Notes = append(pi.Notes, "git log: "+firstLine(err.Error()))
		return finish()
	}
	pi.CacheHit = hit

	seedPaths := make([]string, 0, len(pi.Seeds))
	for _, s := range pi.Seeds {
		seedPaths = append(seedPaths, s.Path)
	}
	pi.CoChange = coChange(commits, seedPaths, idx, opts)

	relevant := append([]string(nil), seedPaths...)
	for _, c := range pi.CoChange {
		relevant = append(relevant, c.Path)
	}
	relevant = uniqueCapped(relevant, impactMaxRelevant)
	pi.Hotspots = hotspots(commits, relevant, opts.Now())
	for _, p := range relevant {
		if isTestFile(p) {
			continue
		}
		pi.Coverage = append(pi.Coverage, Coverage{Path: p, Test: idx.testFor(p)})
	}
	return finish()
}

// RelevantFiles returns seeds then co-change partners (for area matching).
func (pi ProjectImpact) RelevantFiles() []string {
	var out []string
	for _, s := range pi.Seeds {
		out = append(out, s.Path)
	}
	for _, c := range pi.CoChange {
		out = append(out, c.Path)
	}
	return uniqueCapped(out, impactMaxRelevant)
}

// MissingCoChanges returns co-change partners of changed files that were NOT changed: the
// Blind Critic checklist of "historically coupled, untouched here".
func (pi ProjectImpact) MissingCoChanges(changed []string) []CoChange {
	set := make(map[string]bool, len(changed))
	for _, c := range changed {
		set[normalizeRel(c)] = true
	}
	var out []CoChange
	for _, c := range pi.CoChange {
		if !set[c.Path] {
			out = append(out, c)
		}
	}
	return out
}

// --- mentions ---------------------------------------------------------------------------

var (
	tokenRe    = regexp.MustCompile("`[^`\n]{2,80}`|[A-Za-z0-9_][A-Za-z0-9_./\\\\-]*")
	identRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{3,63}$`)
	camelRe    = regexp.MustCompile(`[a-z0-9][A-Z]|[A-Z]{2,}[a-z]`)
	extRe      = regexp.MustCompile(`\.[A-Za-z0-9]{1,8}$`)
	mentionsRe = regexp.MustCompile(`@[a-zA-Z0-9_-]+`)
)

// extractMentions returns file-like tokens and code identifiers cited in the demand.
// Identifiers count only when backticked, camelCase/PascalCase with an inner hump, or
// snake_case — plain words never seed (no NLP guessing).
func extractMentions(prompt string) (paths, symbols []string) {
	prompt = mentionsRe.ReplaceAllString(prompt, " ")
	seenP, seenS := map[string]bool{}, map[string]bool{}
	for _, raw := range tokenRe.FindAllString(prompt, -1) {
		quoted := strings.HasPrefix(raw, "`")
		tok := strings.Trim(raw, "`")
		tok = strings.TrimRight(tok, ".,;:)")
		tok = strings.ReplaceAll(tok, "\\", "/")
		if tok == "" {
			continue
		}
		if strings.Contains(tok, "/") || (extRe.MatchString(tok) && !identRe.MatchString(tok)) {
			if !seenP[tok] {
				seenP[tok] = true
				paths = append(paths, tok)
			}
			continue
		}
		// `Pedido.save()` -> Pedido, save: an explicitly quoted token keeps every segment.
		segments := []string{tok}
		if quoted {
			segments = strings.FieldsFunc(tok, func(r rune) bool { return strings.ContainsRune(".():, ", r) })
		}
		for _, name := range segments {
			if !identRe.MatchString(name) {
				continue
			}
			if !(quoted || camelRe.MatchString(name) || strings.Contains(strings.Trim(name, "_"), "_")) {
				continue
			}
			if !seenS[name] && len(symbols) < impactMaxSymbols {
				seenS[name] = true
				symbols = append(symbols, name)
			}
		}
	}
	return paths, symbols
}

// --- files ------------------------------------------------------------------------------

type fileIndex struct {
	set    map[string]bool
	byBase map[string][]string
}

func newFileIndex(files []string) *fileIndex {
	idx := &fileIndex{set: make(map[string]bool, len(files)), byBase: make(map[string][]string)}
	for _, f := range files {
		idx.set[f] = true
		b := path.Base(f)
		idx.byBase[b] = append(idx.byBase[b], f)
	}
	return idx
}

func (x *fileIndex) has(p string) bool { return x.set[p] }

// resolve maps a mention to repo files: exact path, path suffix, or unique-ish basename.
func (x *fileIndex) resolve(m string) []string {
	m = strings.TrimPrefix(normalizeRel(m), "./")
	if x.set[m] {
		return []string{m}
	}
	if strings.Contains(m, "/") {
		var out []string
		for f := range x.set {
			if strings.HasSuffix(f, "/"+m) {
				out = append(out, f)
			}
		}
		sort.Strings(out)
		if len(out) <= 3 {
			return out
		}
		return nil
	}
	if c := x.byBase[m]; len(c) > 0 && len(c) <= 3 {
		return c
	}
	return nil
}

// testFor finds a conventional test file for p ("" when none).
func (x *fileIndex) testFor(p string) string {
	dir, base := path.Split(p)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if ext == ".go" {
		cand := dir + stem + "_test.go"
		if x.set[cand] {
			return cand
		}
		return ""
	}
	for _, name := range []string{stem + "_test" + ext, stem + "Test" + ext, stem + ".test" + ext, stem + ".spec" + ext, "test_" + stem + ext} {
		if c := x.byBase[name]; len(c) > 0 {
			return c[0]
		}
	}
	return ""
}

// IsTestFile reports whether p follows conventional test-file naming.
func IsTestFile(p string) bool { return isTestFile(p) }

// UncoveredFiles returns the subset of paths (excluding test files themselves) that have no
// conventional test file in repoDir (0 tokens, git ls-files lookup).
func UncoveredFiles(ctx context.Context, repoDir string, paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	files, err := lsFiles(ctx, repoDir)
	if err != nil {
		return nil
	}
	idx := newFileIndex(files)
	var out []string
	seen := make(map[string]bool, len(paths))
	for _, raw := range paths {
		p := normalizeRel(raw)
		if p == "" || seen[p] || isTestFile(p) {
			continue
		}
		seen[p] = true
		if idx.testFor(p) == "" {
			out = append(out, p)
		}
	}
	return out
}

var (
	diffHunkSymRe = regexp.MustCompile(`^@@ [^@]+ @@\s*(?:.*?\b(?:func|function|def|class)\s+(?:\([^)]*\)\s*)?&?([A-Za-z_][A-Za-z0-9_]{2,63})|.*?([A-Za-z_][A-Za-z0-9_]{3,63})\s*\()`)
	declSymRe     = regexp.MustCompile(`(?m)^\s*(?:(?:export\s+|public\s+|protected\s+|private\s+|static\s+|abstract\s+|final\s+|async\s+)*(?:func|function|def|class)\s+(?:\([^)]*\)\s*)?&?([A-Za-z_][A-Za-z0-9_]{2,63})|(?:public|protected|private|static|Future(?:<[^>]+>)?|Stream(?:<[^>]+>)?|Widget|void|bool|int|double|String)\s+([A-Za-z_][A-Za-z0-9_]{3,63})\s*\()`)
	skipSymNames  = map[string]bool{
		"main": true, "init": true, "test": true, "setup": true, "teardown": true,
		"build": true, "dispose": true, "initState": true, "toString": true,
		"return": true, "switch": true, "while": true, "catch": true, "super": true,
	}
)

func declaredSymbolsInFile(fullPath string) []string {
	data, err := os.ReadFile(fullPath)
	if err != nil || len(data) == 0 {
		return nil
	}
	if len(data) > 128*1024 {
		data = data[:128*1024]
	}
	return extractDeclsFromText(string(data))
}

func extractDeclsFromText(src string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range declSymRe.FindAllStringSubmatch(src, 32) {
		sym := m[1]
		if sym == "" {
			sym = m[2]
		}
		if sym == "" || skipSymNames[sym] || seen[sym] {
			continue
		}
		seen[sym] = true
		out = append(out, sym)
		if len(out) >= impactMaxSymbols {
			break
		}
	}
	return out
}

// UntouchedCallers inspects `git diff -U0` and changed non-test files in repoDir to extract
// modified symbols, then runs `git grep` to return references located in files NOT in changed
// (0 tokens). Used by the Legacy Blind Critic checklist (M25).
func UntouchedCallers(ctx context.Context, repoDir string, changed []string, timeout time.Duration) []ImpactCaller {
	if len(changed) == 0 || repoDir == "" {
		return nil
	}
	if timeout <= 0 {
		timeout = DefaultImpactTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	changedSet := make(map[string]bool, len(changed))
	for _, c := range changed {
		changedSet[normalizeRel(c)] = true
	}

	var syms []string
	seenSym := map[string]bool{}
	addSym := func(s string) {
		if s == "" || skipSymNames[s] || seenSym[s] || len(syms) >= impactMaxSymbols {
			return
		}
		seenSym[s] = true
		syms = append(syms, s)
	}

	if diffOut, err := gitImpact(cctx, repoDir, "diff", "-U0", "HEAD"); err == nil {
		for _, line := range strings.Split(diffOut, "\n") {
			if m := diffHunkSymRe.FindStringSubmatch(line); len(m) >= 3 {
				if m[1] != "" {
					addSym(m[1])
				} else if m[2] != "" {
					addSym(m[2])
				}
				continue
			}
			if (strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++")) ||
				(strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---")) {
				for _, sym := range extractDeclsFromText(line[1:]) {
					addSym(sym)
				}
			}
		}
	}
	for _, p := range changed {
		np := normalizeRel(p)
		if np == "" || isTestFile(np) {
			continue
		}
		for _, sym := range declaredSymbolsInFile(filepath.Join(repoDir, filepath.FromSlash(np))) {
			addSym(sym)
		}
	}

	var out []ImpactCaller
	seenHit := map[string]bool{}
	for _, sym := range syms {
		if cctx.Err() != nil || len(out) >= impactMaxCallers {
			break
		}
		callers, _, _ := grepSymbol(cctx, repoDir, sym)
		for _, c := range callers {
			np := normalizeRel(c.Path)
			if changedSet[np] || isTestFile(np) {
				continue
			}
			key := fmt.Sprintf("%s:%d:%s", np, c.Line, c.Symbol)
			if seenHit[key] {
				continue
			}
			seenHit[key] = true
			out = append(out, c)
			if len(out) >= impactMaxCallers {
				break
			}
		}
	}
	return out
}

func isTestFile(p string) bool {
	b := path.Base(p)
	stem := strings.TrimSuffix(b, path.Ext(b))
	lower := strings.ToLower(stem)
	return strings.HasSuffix(stem, "Test") || strings.HasSuffix(lower, "_test") || strings.HasSuffix(lower, ".test") ||
		strings.HasSuffix(lower, ".spec") || strings.HasPrefix(lower, "test_")
}

func normalizeRel(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if p == "" {
		return ""
	}
	return path.Clean(p)
}

func uniqueCapped(in []string, max int) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if len(out) == max {
			break
		}
	}
	return out
}

// --- git --------------------------------------------------------------------------------

func gitImpact(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotepath=off"}, args...)...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func lsFiles(ctx context.Context, dir string) ([]string, error) {
	out, err := gitImpact(ctx, dir, "ls-files")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			files = append(files, l)
			if len(files) >= impactMaxLsFiles {
				break
			}
		}
	}
	return files, nil
}

// grepSymbol lists references to sym (fixed string, whole word, text files only).
func grepSymbol(ctx context.Context, dir, sym string) ([]ImpactCaller, bool, []string) {
	out, err := gitImpact(ctx, dir, "grep", "-n", "-I", "-w", "-F", "--max-count=5", "-e", sym)
	if err != nil && strings.TrimSpace(out) == "" {
		return nil, false, nil // exit 1 = no match
	}
	var callers []ImpactCaller
	truncated := false
	fileSet := map[string]bool{}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) < 3 {
			continue
		}
		n, err := strconv.Atoi(parts[1])
		if err != nil {
			continue
		}
		if !fileSet[parts[0]] {
			fileSet[parts[0]] = true
			files = append(files, parts[0])
		}
		if len(callers) >= impactMaxCallersPerSym {
			truncated = true
			continue
		}
		text := strings.TrimSpace(parts[2])
		if r := []rune(text); len(r) > 120 {
			text = string(r[:120]) + "…"
		}
		callers = append(callers, ImpactCaller{Symbol: sym, Path: parts[0], Line: n, Text: text})
	}
	return callers, truncated, files
}

type logCommit struct {
	SHA     string   `json:"sha"`
	Time    int64    `json:"time"`
	Subject string   `json:"subject"`
	Files   []string `json:"files"`
}

// loadHistory returns the parsed `git log --name-only` of HEAD, cached per project + HEAD.
func loadHistory(ctx context.Context, in ImpactInput, head string, opts ImpactOptions) ([]logCommit, bool, error) {
	var cachePath string
	if opts.CacheDir != "" && head != "" {
		cachePath = filepath.Join(opts.CacheDir, safeName(in.Project), fmt.Sprintf("%s-%d.json", head, opts.HistoryCommits))
		if data, err := os.ReadFile(cachePath); err == nil {
			var commits []logCommit
			if json.Unmarshal(data, &commits) == nil {
				return commits, true, nil
			}
		}
	}
	out, err := gitImpact(ctx, in.RepoDir, "log", "--no-merges", "--name-only", "-n", strconv.Itoa(opts.HistoryCommits), "--format=%x1e%H%x1f%ct%x1f%s", "HEAD")
	if err != nil {
		return nil, false, err
	}
	var commits []logCommit
	for _, rec := range strings.Split(out, "\x1e") {
		rec = strings.TrimLeft(rec, "\n")
		if rec == "" {
			continue
		}
		header, rest, _ := strings.Cut(rec, "\n")
		f := strings.SplitN(header, "\x1f", 3)
		if len(f) < 3 {
			continue
		}
		ts, _ := strconv.ParseInt(f[1], 10, 64)
		c := logCommit{SHA: f[0], Time: ts, Subject: f[2]}
		for _, l := range strings.Split(rest, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				c.Files = append(c.Files, l)
			}
		}
		commits = append(commits, c)
	}
	if cachePath != "" {
		if data, err := json.Marshal(commits); err == nil {
			_ = writeFileAtomic(cachePath, data)
		}
	}
	return commits, false, nil
}

func coChange(commits []logCommit, seeds []string, idx *fileIndex, opts ImpactOptions) []CoChange {
	seedSet := make(map[string]bool, len(seeds))
	for _, s := range seeds {
		seedSet[s] = true
	}
	seedCount := map[string]int{}
	pair := map[string]map[string]int{}
	for _, c := range commits {
		if len(c.Files) > opts.MaxCommitFiles {
			continue // mass formatting / vendoring commits carry no coupling signal
		}
		for _, s := range c.Files {
			if !seedSet[s] {
				continue
			}
			seedCount[s]++
			for _, o := range c.Files {
				if o == s || seedSet[o] || !idx.has(o) {
					continue
				}
				if pair[s] == nil {
					pair[s] = map[string]int{}
				}
				pair[s][o]++
			}
		}
	}
	var out []CoChange
	for _, s := range seeds {
		var cands []CoChange
		for o, n := range pair[s] {
			conf := float64(n) / float64(seedCount[s])
			if n >= opts.MinSupport && conf >= opts.MinConfidence {
				cands = append(cands, CoChange{Seed: s, Path: o, Support: n, Confidence: conf})
			}
		}
		sort.Slice(cands, func(i, j int) bool {
			if cands[i].Support != cands[j].Support {
				return cands[i].Support > cands[j].Support
			}
			return cands[i].Path < cands[j].Path
		})
		if len(cands) > opts.TopK {
			cands = cands[:opts.TopK]
		}
		out = append(out, cands...)
	}
	return out
}

var fixSubjectRe = regexp.MustCompile(`(?i)^(fix|hotfix|bugfix)\b`)

func hotspots(commits []logCommit, relevant []string, now time.Time) []Hotspot {
	rel := make(map[string]*Hotspot, len(relevant))
	for _, p := range relevant {
		rel[p] = &Hotspot{Path: p}
	}
	cutoff := now.Add(-impactHotspotWindow).Unix()
	for _, c := range commits {
		if c.Time < cutoff {
			continue
		}
		isFix := fixSubjectRe.MatchString(c.Subject)
		for _, f := range c.Files {
			if h, ok := rel[f]; ok {
				h.Changes90d++
				if isFix {
					h.FixCommits++
				}
			}
		}
	}
	var out []Hotspot
	for _, p := range relevant {
		if h := rel[p]; h.Changes90d > 0 {
			out = append(out, *h)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Changes90d > out[j].Changes90d })
	return out
}

// --- rendering --------------------------------------------------------------------------

// Markdown renders the report for 01-impact.md and the prompts (<= 150 lines).
func (r *ImpactReport) Markdown() string {
	var lines []string
	add := func(format string, a ...any) { lines = append(lines, fmt.Sprintf(format, a...)) }
	add("# MAPA DE IMPACTO (determinístico, 0 tokens)")
	add("")
	add("_Sinais do git: confirme no código antes de agir. Co-change = arquivos que historicamente mudam juntos._")
	for _, p := range r.Projects {
		add("")
		add("## `@%s`", p.Project)
		if len(p.Seeds) == 0 {
			for _, n := range p.Notes {
				add("- %s", n)
			}
			continue
		}
		add("### Sementes")
		for _, s := range p.Seeds {
			add("- `%s` (%s)", s.Path, s.Reason)
		}
		if len(p.Callers) > 0 {
			add("### Referências a símbolos citados")
			for _, c := range p.Callers {
				add("- `%s` em `%s:%d` — %s", c.Symbol, c.Path, c.Line, c.Text)
			}
			if p.CallersTruncated {
				add("- … (truncado)")
			}
		}
		if len(p.CoChange) > 0 {
			add("### Co-change (acoplamento histórico)")
			for _, c := range p.CoChange {
				add("- `%s` ↔ `%s` — %d commits (%.0f%%)", c.Seed, c.Path, c.Support, c.Confidence*100)
			}
		}
		if len(p.Hotspots) > 0 {
			add("### Hotspots (90 dias)")
			for _, h := range p.Hotspots {
				add("- `%s` — %d mudanças, %d fix", h.Path, h.Changes90d, h.FixCommits)
			}
		}
		if len(p.Coverage) > 0 {
			var without []string
			for _, c := range p.Coverage {
				if c.Test == "" {
					without = append(without, "`"+c.Path+"`")
				}
			}
			if len(without) > 0 {
				add("### Sem teste por convenção")
				add("- %s", strings.Join(without, ", "))
			}
		}
		if len(p.Areas) > 0 {
			add("### Áreas carregadas")
			add("- %s", strings.Join(p.Areas, ", "))
		}
		for _, n := range p.Notes {
			add("- _nota: %s_", n)
		}
	}
	if len(lines) > impactMaxMarkdownLines {
		lines = append(lines[:impactMaxMarkdownLines-1], "… (truncado)")
	}
	return strings.Join(lines, "\n") + "\n"
}

// Counts returns totals for status lines (callers, co-change pairs, loaded areas).
func (r *ImpactReport) Counts() (callers, coChange, areas int) {
	if r == nil {
		return
	}
	for _, p := range r.Projects {
		callers += len(p.Callers)
		coChange += len(p.CoChange)
		areas += len(p.Areas)
	}
	return
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r == '.' {
			return '_'
		}
		return r
	}, s)
	if s == "" {
		return "_"
	}
	return s
}

func writeFileAtomic(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".impact-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, p); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
