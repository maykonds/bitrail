package tui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/atotto/clipboard"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/muesli/termenv"

	"bitrail/internal/config"
	"bitrail/internal/contracts"
	"bitrail/internal/orchestrator"
	"bitrail/internal/tui/modals"
	"bitrail/internal/tui/panes"
)

// clipboardResultMsg reports the outcome of a copy (status line feedback).
type clipboardResultMsg struct {
	what string
	via  string
	err  error
}

// editorClosedMsg is delivered when the $EDITOR process launched by [o] exits.
type editorClosedMsg struct{ err error }

// fileLineRe matches the first `path/to/file.ext:line` reference of a check output
// (flutter analyze, go vet, php -l, tsc, eslint …).
var fileLineRe = regexp.MustCompile(`([A-Za-z0-9_./\\-]+\.[A-Za-z0-9]+):(\d+)`)

// workDirFor resolves where a project's checks ran for the inspected run: the session's
// worktree, else the deterministic <worktree_base_dir>/<run_id>/<project> if it still exists,
// else the project repository itself.
func (a *App) workDirFor(runID, project string) string {
	if wt := a.rightPane.Artifacts.Worktrees[project]; wt != "" {
		return wt
	}
	if a.opts.Config != nil && a.opts.Config.Guardrails.UseGitWorktree {
		if base, err := orchestrator.WorktreeBaseDir(a.opts.Config, a.opts.HomeDir); err == nil {
			wt := filepath.Join(base, runID, project)
			if info, err := os.Stat(wt); err == nil && info.IsDir() {
				return wt
			}
		}
	}
	if a.opts.ProjectsFile != nil {
		if p, ok := a.opts.ProjectsFile.Projects[project]; ok {
			if dir, err := config.ExpandPath(p.Path); err == nil {
				return dir
			}
		}
	}
	return ""
}

// buildFailureItems lists every Gate 1 check (failed first), scope violation and Critic
// defect of art with a copyable reproduction and, when known, the file to open.
func buildFailureItems(art panes.RunArtifacts, runID string, workDir func(runID, project string) string) []modals.FailureItem {
	var failed, passed []modals.FailureItem
	if g := art.Gate1; g != nil {
		for _, c := range g.ProjectChecks {
			wd := workDir(runID, c.Project)
			it := modals.FailureItem{
				Label:  fmt.Sprintf("%s @%s `%s` -> exit=%d", checkMark(c.ExitCode), c.Project, c.Command, c.ExitCode),
				Copy:   reproCommand(wd, c.Command),
				Output: strings.TrimSpace(c.OutputTail),
				Failed: c.ExitCode != 0,
			}
			it.File, it.Line = firstFileRef(wd, c.OutputTail)
			if it.Failed {
				failed = append(failed, it)
			} else {
				passed = append(passed, it)
			}
		}
		for _, v := range g.ScopeViolations {
			wd := workDir(runID, v.Project)
			failed = append(failed, modals.FailureItem{
				Label:  fmt.Sprintf("✗ scope @%s %s (%s)", v.Project, v.File, v.Status),
				Copy:   reproCommand(wd, "git diff -- "+shellQuote(v.File)),
				File:   joinIfRel(wd, v.File),
				Failed: true,
			})
		}
	}
	if r := art.Review; r != nil {
		for _, d := range r.Defects {
			wd := workDir(runID, d.Project)
			text := strings.TrimSpace(fmt.Sprintf("[%s] %s:%s — %s\nEsperado: %s", d.Severity, d.File, d.LineHint, d.Issue, d.Expected))
			failed = append(failed, modals.FailureItem{
				Label:  fmt.Sprintf("✗ %s %s @%s %s", d.ID, d.Severity, d.Project, d.File),
				Copy:   text,
				Output: d.Issue,
				File:   joinIfRel(wd, d.File),
				Line:   leadingInt(d.LineHint),
				Failed: true,
			})
		}
	}
	return append(failed, passed...)
}

func checkMark(exit int) string {
	if exit != 0 {
		return "✗"
	}
	return "✓"
}

func reproCommand(workDir, command string) string {
	if workDir == "" {
		return command
	}
	return "cd " + shellQuote(workDir) + " && " + command
}

// shellQuote single-quotes s only when it contains characters a POSIX shell would split on.
func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"$`\\;&|<>()*?[]{}!#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func joinIfRel(workDir, file string) string {
	file = strings.TrimSpace(file)
	if file == "" || filepath.IsAbs(file) || workDir == "" {
		return file
	}
	return filepath.Join(workDir, file)
}

// firstFileRef returns the first `file:line` of output that exists under workDir.
func firstFileRef(workDir, output string) (string, int) {
	if workDir == "" {
		return "", 0
	}
	for _, m := range fileLineRe.FindAllStringSubmatch(output, 20) {
		path := joinIfRel(workDir, m[1])
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			n, _ := strconv.Atoi(m[2])
			return path, n
		}
	}
	return "", 0
}

func leadingInt(s string) int {
	s = strings.TrimSpace(s)
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	n, _ := strconv.Atoi(s[:end])
	return n
}

// copyToClipboardCmd copies text via the system clipboard (xclip/xsel/wl-copy/pbcopy) and
// falls back to OSC 52 (terminal clipboard, also works over SSH).
func copyToClipboardCmd(what, text string) tea.Cmd {
	return func() tea.Msg {
		if text == "" {
			return clipboardResultMsg{what: what, err: fmt.Errorf("nada para copiar")}
		}
		if os.Getenv("SSH_TTY") == "" {
			if err := clipboard.WriteAll(text); err == nil {
				return clipboardResultMsg{what: what, via: "clipboard"}
			}
		}
		termenv.Copy(text)
		return clipboardResultMsg{what: what, via: "OSC 52"}
	}
}

// openInEditorCmd suspends the TUI and opens file (at line when > 0) in $VISUAL/$EDITOR.
func openInEditorCmd(file string, line int) tea.Cmd {
	editor := strings.TrimSpace(os.Getenv("VISUAL"))
	if editor == "" {
		editor = strings.TrimSpace(os.Getenv("EDITOR"))
	}
	if editor == "" {
		editor = "vi"
	}
	parts := strings.Fields(editor)
	args := append(parts[1:], editorFileArgs(filepath.Base(parts[0]), file, line)...)
	c := exec.Command(parts[0], args...)
	return tea.ExecProcess(c, func(err error) tea.Msg { return editorClosedMsg{err: err} })
}

// editorFileArgs formats the "open at line" arguments for the common editors.
func editorFileArgs(bin, file string, line int) []string {
	if line <= 0 {
		return []string{file}
	}
	loc := fmt.Sprintf("%s:%d", file, line)
	switch bin {
	case "code", "code-insiders", "codium", "cursor", "windsurf":
		return []string{"-g", loc}
	case "hx", "helix", "zed", "subl":
		return []string{loc}
	case "idea", "goland", "phpstorm", "studio":
		return []string{"--line", strconv.Itoa(line), file}
	default: // vi, vim, nvim, nano, emacs, micro, kak …
		return []string{fmt.Sprintf("+%d", line), file}
	}
}

// escalationSummary lists what still fails after the bounded FIX_PASS: each failed Gate 1
// check with the last meaningful line of its output, plus scope violations. A nil or passed
// report means the Blind Critic rejected the diff.
func escalationSummary(g *contracts.Gate1Report) []string {
	if g == nil || g.Passed {
		return []string{"Blind Critic rejeitou o diff após o FIX_PASS (detalhes na aba Resumo)."}
	}
	var out []string
	for _, c := range g.ProjectChecks {
		if c.ExitCode == 0 {
			continue
		}
		line := fmt.Sprintf("✗ @%s `%s` (exit %d)", c.Project, c.Command, c.ExitCode)
		if hint := firstErrorLine(c.OutputTail); hint != "" {
			line += ": " + hint
		}
		out = append(out, line)
	}
	for _, v := range g.ScopeViolations {
		out = append(out, fmt.Sprintf("✗ @%s fora do escopo: %s", v.Project, v.File))
	}
	return out
}

// firstErrorLine picks the most informative line of a check output: the first one that
// mentions an error/exception (headers ending in ':' skipped), else the last non-empty line.
func firstErrorLine(output string) string {
	var last string
	for _, l := range strings.Split(output, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		low := strings.ToLower(l)
		if strings.HasSuffix(l, ":") { // section header such as "There was 1 error:"
			last = l
			continue
		}
		if strings.Contains(low, "error") || strings.Contains(low, "exception") || strings.Contains(low, "fail") {
			return l
		}
		last = l
	}
	return last
}
