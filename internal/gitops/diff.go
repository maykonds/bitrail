package gitops

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// DiffOptions bounds the diff sent to LLM phases (Critic / Consolidate). The zero value
// means unlimited and reproduces the raw diff. The Diff Scope Guard never uses this output:
// it relies on ChangedFiles, i.e. the complete list of changes.
type DiffOptions struct {
	// MaxFileBytes truncates a single file's diff (0 = unlimited).
	MaxFileBytes int
	// MaxTotalBytes caps the whole output; files beyond it become one-line summaries (0 = unlimited).
	MaxTotalBytes int
	// ExcludeGlobs omits matching files (matched against the path and its base name),
	// replacing their diff with a one-line summary.
	ExcludeGlobs []string
	// HiddenGlobs completely hides matching files (e.g. scope_exempt toolchain artifacts)
	// from both the --stat header and the diff body, without emitting summary lines.
	HiddenGlobs []string
}

func (o DiffOptions) budgeted() bool {
	return o.MaxFileBytes > 0 || o.MaxTotalBytes > 0 || len(o.ExcludeGlobs) > 0 || len(o.HiddenGlobs) > 0
}

// Diff returns the unified git diff against HEAD, plus synthetic diffs for untracked files
// so Blind Critic and Consolidate always inspect newly created files as well.
func Diff(ctx context.Context, workDir string) (string, error) {
	return DiffWithOptions(ctx, workDir, DiffOptions{})
}

// DiffWithOptions is Diff with a token budget: the complete `git diff --stat` (plus untracked
// files) comes first so reviewers always see every changed file, then per-file diffs where
// excluded files are summarized and oversized ones truncated.
func DiffWithOptions(ctx context.Context, workDir string, opts DiffOptions) (string, error) {
	trackedDiff, err := runGit(ctx, workDir, "diff", "HEAD")
	headless := false
	if err != nil {
		// Fallback when repo has no commits yet.
		headless = true
		trackedDiff, err = runGit(ctx, workDir, "diff")
		if err != nil {
			return "", fmt.Errorf("git diff: %w", err)
		}
	}

	var untracked []string
	if raw, err := runGit(ctx, workDir, "ls-files", "--others", "--exclude-standard"); err == nil {
		for _, rel := range strings.Split(raw, "\n") {
			if rel = strings.TrimSpace(rel); rel != "" {
				if len(opts.HiddenGlobs) > 0 && MatchGlob(rel, opts.HiddenGlobs) != "" {
					continue
				}
				untracked = append(untracked, rel)
			}
		}
	}

	if !opts.budgeted() {
		var b strings.Builder
		b.WriteString(trackedDiff)
		for _, rel := range untracked {
			chunk, ok := untrackedFileDiff(workDir, rel, 0)
			if !ok {
				continue
			}
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
				b.WriteByte('\n')
			}
			b.WriteString(chunk)
		}
		return b.String(), nil
	}

	var b strings.Builder
	statArgs := []string{"diff", "--stat=200", "HEAD"}
	if headless {
		statArgs = []string{"diff", "--stat=200"}
	}
	stat, _ := runGit(ctx, workDir, statArgs...)
	if len(opts.HiddenGlobs) > 0 {
		stat = filterStatLines(stat, opts.HiddenGlobs)
	}
	b.WriteString("# git diff --stat\n")
	b.WriteString(strings.TrimRight(stat, "\n"))
	if strings.TrimSpace(stat) != "" {
		b.WriteByte('\n')
	}
	for _, rel := range untracked {
		fmt.Fprintf(&b, " %s | untracked\n", normalizeRelPath(rel))
	}
	b.WriteByte('\n')

	chunks := splitDiffChunks(trackedDiff)
	for _, rel := range untracked {
		limit := 0
		if opts.MaxFileBytes > 0 {
			limit = opts.MaxFileBytes + 1 // read just enough to know it must be truncated
		}
		if chunk, ok := untrackedFileDiff(workDir, rel, limit); ok {
			chunks = append(chunks, chunk)
		}
	}

	budgetExceeded := false
	for _, chunk := range chunks {
		p := chunkPath(chunk)
		if len(opts.HiddenGlobs) > 0 && MatchGlob(p, opts.HiddenGlobs) != "" {
			continue
		}
		if glob := MatchGlob(p, opts.ExcludeGlobs); glob != "" {
			b.WriteString(chunkSummary(chunk, p, "excluded by "+glob))
			continue
		}
		if !budgetExceeded && opts.MaxFileBytes > 0 && len(chunk) > opts.MaxFileBytes {
			chunk = truncateChunk(chunk, opts.MaxFileBytes)
		}
		if budgetExceeded || (opts.MaxTotalBytes > 0 && b.Len()+len(chunk) > opts.MaxTotalBytes) {
			budgetExceeded = true
			b.WriteString(chunkSummary(chunk, p, "total diff budget exceeded"))
			continue
		}
		b.WriteString(chunk)
		if !strings.HasSuffix(chunk, "\n") {
			b.WriteByte('\n')
		}
	}
	return b.String(), nil
}

// untrackedFileDiff synthesizes a "new file" diff. maxBytes > 0 limits how much is read.
func untrackedFileDiff(workDir, rel string, maxBytes int) (string, bool) {
	f, err := os.Open(filepath.Join(workDir, filepath.FromSlash(rel)))
	if err != nil {
		return "", false
	}
	defer f.Close()
	var r io.Reader = f
	if maxBytes > 0 {
		r = io.LimitReader(f, int64(maxBytes))
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return "", false
	}
	norm := normalizeRelPath(rel)
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\nnew file mode 100644\n--- /dev/null\n+++ b/%s\n", norm, norm, norm)
	if bytes.IndexByte(data, 0) >= 0 {
		b.WriteString("Binary files /dev/null and b/" + norm + " differ\n")
		return b.String(), true
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", len(lines))
	for _, l := range lines {
		b.WriteString("+" + l + "\n")
	}
	return b.String(), true
}

// splitDiffChunks splits a unified diff into one chunk per "diff --git" section.
func splitDiffChunks(diff string) []string {
	var chunks []string
	start := -1
	for i := 0; i < len(diff); {
		end := strings.IndexByte(diff[i:], '\n')
		lineEnd := len(diff)
		if end >= 0 {
			lineEnd = i + end + 1
		}
		if strings.HasPrefix(diff[i:lineEnd], "diff --git ") {
			if start >= 0 {
				chunks = append(chunks, diff[start:i])
			}
			start = i
		}
		i = lineEnd
	}
	if start >= 0 {
		chunks = append(chunks, diff[start:])
	} else if strings.TrimSpace(diff) != "" {
		chunks = append(chunks, diff)
	}
	return chunks
}

// chunkPath extracts the b/ path of a "diff --git a/X b/Y" header.
func chunkPath(chunk string) string {
	header := chunk
	if nl := strings.IndexByte(chunk, '\n'); nl >= 0 {
		header = chunk[:nl]
	}
	if idx := strings.LastIndex(header, " b/"); idx >= 0 {
		return strings.Trim(header[idx+3:], `"`)
	}
	return strings.TrimPrefix(header, "diff --git ")
}

func chunkStats(chunk string) (added, deleted int) {
	for _, l := range strings.Split(chunk, "\n") {
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
		case strings.HasPrefix(l, "+"):
			added++
		case strings.HasPrefix(l, "-"):
			deleted++
		}
	}
	return added, deleted
}

func chunkSummary(chunk, p, reason string) string {
	added, deleted := chunkStats(chunk)
	return fmt.Sprintf("diff --git a/%s b/%s [omitted: %s, +%d -%d]\n", p, p, reason, added, deleted)
}

// truncateChunk keeps the first max bytes (cut at a line boundary) plus a marker line.
func truncateChunk(chunk string, max int) string {
	cut := chunk[:max]
	if nl := strings.LastIndexByte(cut, '\n'); nl > 0 {
		cut = cut[:nl+1]
	}
	return cut + fmt.Sprintf("[truncated: %d bytes]\n", len(chunk)-len(cut))
}

// filterStatLines removes git diff --stat entries matching hidden globs. If any file line
// is removed, the trailing aggregate summary line ("N files changed, ...") is also omitted
// so the totals never contradict the listed files.
func filterStatLines(stat string, hidden []string) string {
	if strings.TrimSpace(stat) == "" || len(hidden) == 0 {
		return stat
	}
	lines := strings.Split(strings.TrimRight(stat, "\n"), "\n")
	kept := make([]string, 0, len(lines))
	removedAny := false
	for _, line := range lines {
		if idx := strings.Index(line, " | "); idx >= 0 {
			filePart := strings.TrimSpace(line[:idx])
			if MatchGlob(filePart, hidden) != "" {
				removedAny = true
				continue
			}
			kept = append(kept, line)
			continue
		}
		// Summary line (no " | "): keep only if nothing was hidden.
		if !removedAny {
			kept = append(kept, line)
		}
	}
	if len(kept) == 0 {
		return ""
	}
	return strings.Join(kept, "\n") + "\n"
}

// MatchGlob returns the first glob matching the repo-relative path p ("" when none). Each
// glob is matched (path.Match) against the full path and against its base name; in addition
// "dir/**" matches everything under dir and "**/x" matches x at any depth.
func MatchGlob(p string, globs []string) string {
	p = normalizeRelPath(p)
	base := path.Base(p)
	for _, g := range globs {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		if prefix, ok := strings.CutSuffix(g, "/**"); ok && (p == prefix || strings.HasPrefix(p, prefix+"/")) {
			return g
		}
		pattern := strings.TrimPrefix(g, "**/")
		if ok, _ := path.Match(pattern, p); ok {
			return g
		}
		if ok, _ := path.Match(pattern, base); ok {
			return g
		}
		if pattern != g {
			// "**/dir/x": match any trailing segment sequence of p.
			for rest := p; ; {
				i := strings.IndexByte(rest, '/')
				if i < 0 {
					break
				}
				rest = rest[i+1:]
				if ok, _ := path.Match(pattern, rest); ok {
					return g
				}
			}
		}
	}
	return ""
}
