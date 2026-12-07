package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"bitrail/templates"
)

// ComposeOptions controls which layers are assembled by the 4-layer skill composer.
type ComposeOptions struct {
	Stacks            []string
	ProjectIDs        []string
	ProjectSkillPaths []string
	Phase             string
	// PhaseOnly composes only the phase layer. Used when the prompt already embeds
	// 01-context.md, which carries the global, stack and project layers (no duplication).
	PhaseOnly bool
}

// SkillEntry represents a single loaded skill file in its layer.
type SkillEntry struct {
	Layer   string
	RelPath string
	Content string
}

// ComposedSkills holds the ordered skill entries from Global -> Stack -> Project -> Phase.
type ComposedSkills struct {
	Entries []SkillEntry
}

// LoadedFiles returns the relative paths of all loaded skill files in composition order.
func (c ComposedSkills) LoadedFiles() []string {
	out := make([]string, 0, len(c.Entries))
	for _, e := range c.Entries {
		out = append(out, e.RelPath)
	}
	return out
}

// Render formats the composed skills as Markdown sections.
func (c ComposedSkills) Render() string {
	if len(c.Entries) == 0 {
		return ""
	}
	var b strings.Builder
	for i, e := range c.Entries {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "<!-- skill:%s (%s) -->\n", e.Layer, e.RelPath)
		b.WriteString(strings.TrimSpace(e.Content))
	}
	b.WriteByte('\n')
	return b.String()
}

// PhaseSchemaHint returns the first ```json fenced block of the phase-layer skill, i.e. the
// calibrated contract schema (ADR-007). The phase skill stays the single source of truth;
// an empty string is returned when the phase skill has no JSON block.
func (c ComposedSkills) PhaseSchemaHint() string {
	for i := len(c.Entries) - 1; i >= 0; i-- {
		e := c.Entries[i]
		if e.Layer != "phase" {
			continue
		}
		const open = "```json"
		start := strings.Index(e.Content, open)
		if start == -1 {
			return ""
		}
		body := e.Content[start+len(open):]
		if nl := strings.IndexByte(body, '\n'); nl != -1 {
			body = body[nl+1:]
		}
		end := strings.Index(body, "```")
		if end == -1 {
			return ""
		}
		return strings.TrimSpace(body[:end])
	}
	return ""
}

// Composer loads and composes skills in strict 4-layer order: Global -> Stack -> Project -> Phase.
type Composer struct {
	skillsDir string
}

// New creates a Composer rooted at skillsDir (typically ~/.bitrail/skills).
func New(skillsDir string) *Composer {
	return &Composer{skillsDir: skillsDir}
}

// Compose builds ComposedSkills following Global -> Stack -> Project -> Phase, deduplicating paths.
func (c *Composer) Compose(opts ComposeOptions) (ComposedSkills, error) {
	var result ComposedSkills
	seen := make(map[string]struct{})

	addFile := func(layer, relPath string, required bool) error {
		cleanRel := filepath.ToSlash(filepath.Clean(relPath))
		if strings.HasPrefix(cleanRel, "../") || cleanRel == ".." || filepath.IsAbs(relPath) {
			return fmt.Errorf("invalid skill path %q: must be relative inside skills dir", relPath)
		}
		if _, dup := seen[cleanRel]; dup {
			return nil
		}
		fullPath := filepath.Join(c.skillsDir, filepath.FromSlash(cleanRel))
		data, err := os.ReadFile(fullPath)
		if os.IsNotExist(err) {
			// Homes initialized by an older bitrail lack newer built-in skills: use the embedded copy.
			if embedded, ok := EmbeddedBuiltin(cleanRel); ok {
				data, err = embedded, nil
			}
		}
		if err != nil {
			if os.IsNotExist(err) && !required {
				return nil
			}
			return fmt.Errorf("read %s skill %q: %w", layer, cleanRel, err)
		}
		seen[cleanRel] = struct{}{}
		result.Entries = append(result.Entries, SkillEntry{
			Layer:   layer,
			RelPath: cleanRel,
			Content: string(data),
		})
		return nil
	}

	if opts.PhaseOnly {
		if phase := strings.TrimSpace(opts.Phase); phase != "" {
			if err := addFile("phase", "phases/"+phase+".md", true); err != nil {
				return ComposedSkills{}, err
			}
		}
		return result, nil
	}

	// Layer 1: Global (global/base.md first, then any additional global/*.md sorted).
	if err := addFile("global", "global/base.md", false); err != nil {
		return ComposedSkills{}, err
	}
	globalDir := filepath.Join(c.skillsDir, "global")
	if entries, err := os.ReadDir(globalDir); err == nil {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			if err := addFile("global", "global/"+name, false); err != nil {
				return ComposedSkills{}, err
			}
		}
	}

	// Layer 2: Stack (stacks/<stack>.md).
	for _, stack := range opts.Stacks {
		st := strings.TrimSpace(stack)
		if st == "" {
			continue
		}
		if err := addFile("stack", "stacks/"+st+".md", false); err != nil {
			return ComposedSkills{}, err
		}
	}

	// Layer 3: Project (explicit project skill paths + projects/<id>.md).
	for _, p := range opts.ProjectSkillPaths {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		if err := addFile("project", trimmed, false); err != nil {
			return ComposedSkills{}, err
		}
	}
	for _, id := range opts.ProjectIDs {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		if err := addFile("project", "projects/"+trimmed+".md", false); err != nil {
			return ComposedSkills{}, err
		}
	}

	// Layer 4: Phase (phases/<phase>.md, required when explicitly requested).
	if phase := strings.TrimSpace(opts.Phase); phase != "" {
		if err := addFile("phase", "phases/"+phase+".md", true); err != nil {
			return ComposedSkills{}, err
		}
	}

	return result, nil
}

// ComposeExplicit loads ONLY the explicitly named relative skill paths (e.g. "intent/intent-compiler.md")
// without auto-injecting global, stack, project, or phase layers.
func (c *Composer) ComposeExplicit(relPaths ...string) (ComposedSkills, error) {
	var result ComposedSkills
	seen := make(map[string]struct{}, len(relPaths))
	for _, raw := range relPaths {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		cleanRel := filepath.ToSlash(filepath.Clean(trimmed))
		if strings.HasPrefix(cleanRel, "../") || cleanRel == ".." || filepath.IsAbs(trimmed) {
			return ComposedSkills{}, fmt.Errorf("invalid skill path %q: must be relative inside skills dir", trimmed)
		}
		if _, dup := seen[cleanRel]; dup {
			continue
		}
		fullPath := filepath.Join(c.skillsDir, filepath.FromSlash(cleanRel))
		data, err := os.ReadFile(fullPath)
		if err != nil {
			return ComposedSkills{}, fmt.Errorf("read explicit skill %q: %w", cleanRel, err)
		}
		seen[cleanRel] = struct{}{}
		result.Entries = append(result.Entries, SkillEntry{
			Layer:   "explicit",
			RelPath: cleanRel,
			Content: string(data),
		})
	}
	return result, nil
}

// BuiltinDirs are the skill folders bitrail owns (shipped as embedded templates and refreshed by
// `bitrail init --upgrade`); global/, stacks/ and projects/ belong to the operator.
var BuiltinDirs = []string{"phases/", "intent/"}

// IsBuiltin reports whether relPath (slash-separated, relative to the skills dir) is a
// bitrail-owned skill.
func IsBuiltin(relPath string) bool {
	for _, d := range BuiltinDirs {
		if strings.HasPrefix(relPath, d) {
			return true
		}
	}
	return false
}

// EmbeddedBuiltin returns the embedded template of a bitrail-owned skill (phases/, intent/).
func EmbeddedBuiltin(relPath string) ([]byte, bool) {
	if !IsBuiltin(relPath) {
		return nil, false
	}
	data, err := templates.FS.ReadFile("skills/" + relPath)
	return data, err == nil
}
