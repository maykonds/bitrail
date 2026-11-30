package modals

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"koda/internal/config"
	"koda/internal/tui/panes"
)

// ProjectModalMode distinguishes creating a new project from editing an existing one.
type ProjectModalMode int

const (
	ProjectModeCreate ProjectModalMode = iota
	ProjectModeEdit
)

const (
	fieldProjectID = iota
	fieldProjectPath
	fieldProjectStack
	fieldProjectBranch
	projectFieldCount
)

var validProjectIDRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// ProjectModalResult is emitted when the user saves a project in ProjectModal.
type ProjectModalResult struct {
	Mode       ProjectModalMode
	OriginalID string
	ID         string
	Config     config.ProjectConfig
}

// ProjectModal implements the add/edit project dialog with live directory autocomplete.
type ProjectModal struct {
	Open       bool
	Mode       ProjectModalMode
	OriginalID string
	BaseConfig config.ProjectConfig

	FocusIdx    int
	IDInput     textinput.Model
	PathInput   textinput.Model
	StackInput  textinput.Model
	BranchInput textinput.Model

	ExistingIDs map[string]struct{}

	Suggestions []string
	SuggestIdx  int
	// dirCache memoizes directory listings while the modal is open (reset on Hide).
	dirCache dirListCache
	ErrorMsg string

	width int
}

// NewProjectModal constructs an initialized ProjectModal.
func NewProjectModal() *ProjectModal {
	idIn := textinput.New()
	idIn.Placeholder = "ex: meu-projeto (usado como @meu-projeto)"
	idIn.CharLimit = 80
	idIn.Width = 58

	pathIn := textinput.New()
	pathIn.Placeholder = "ex: ~/projetos/meu-projeto (Tab completa diretórios)"
	pathIn.CharLimit = 400
	pathIn.Width = 58

	stackIn := textinput.New()
	stackIn.Placeholder = "ex: go, ts, flutter, php (opcional)"
	stackIn.CharLimit = 60
	stackIn.Width = 58

	branchIn := textinput.New()
	branchIn.Placeholder = "main (opcional)"
	branchIn.CharLimit = 80
	branchIn.Width = 58

	return &ProjectModal{
		IDInput:     idIn,
		PathInput:   pathIn,
		StackInput:  stackIn,
		BranchInput: branchIn,
		width:       74,
	}
}

// ShowCreate opens the modal for adding a new project.
func (m *ProjectModal) ShowCreate(pf *config.ProjectsFile) tea.Cmd {
	m.Open = true
	m.dirCache = nil
	m.Mode = ProjectModeCreate
	m.OriginalID = ""
	m.BaseConfig = config.ProjectConfig{}
	m.ErrorMsg = ""
	m.loadExistingIDs(pf)

	m.IDInput.SetValue("")
	m.PathInput.SetValue("")
	m.StackInput.SetValue("")
	m.BranchInput.SetValue("main")

	return m.setFocus(fieldProjectID)
}

// ShowEdit opens the modal pre-filled with an existing project's configuration.
func (m *ProjectModal) ShowEdit(id string, cfg config.ProjectConfig, pf *config.ProjectsFile) tea.Cmd {
	m.Open = true
	m.dirCache = nil
	m.Mode = ProjectModeEdit
	m.OriginalID = id
	m.BaseConfig = cfg
	m.ErrorMsg = ""
	m.loadExistingIDs(pf)

	m.IDInput.SetValue(id)
	m.IDInput.CursorEnd()
	m.PathInput.SetValue(cfg.Path)
	m.PathInput.CursorEnd()
	m.StackInput.SetValue(cfg.Stack)
	m.StackInput.CursorEnd()
	m.BranchInput.SetValue(cfg.DefaultBranch)
	m.BranchInput.CursorEnd()

	return m.setFocus(fieldProjectID)
}

// Hide closes the modal and blurs all inputs.
func (m *ProjectModal) Hide() {
	m.Open = false
	m.dirCache = nil // directory listings may change while the modal is closed
	m.ErrorMsg = ""
	m.Suggestions = nil
	m.SuggestIdx = 0
	m.IDInput.Blur()
	m.PathInput.Blur()
	m.StackInput.Blur()
	m.BranchInput.Blur()
}

// SetWidth updates modal width based on terminal dimensions.
func (m *ProjectModal) SetWidth(termWidth int) {
	w := termWidth - 10
	if w > 86 {
		w = 86
	}
	if w < 46 {
		w = 46
	}
	m.width = w
	inW := w - 10
	if inW < 24 {
		inW = 24
	}
	m.IDInput.Width = inW
	m.PathInput.Width = inW
	m.StackInput.Width = inW
	m.BranchInput.Width = inW
}

func (m *ProjectModal) loadExistingIDs(pf *config.ProjectsFile) {
	m.ExistingIDs = make(map[string]struct{})
	if pf == nil {
		return
	}
	for id := range pf.Projects {
		m.ExistingIDs[id] = struct{}{}
	}
}

func (m *ProjectModal) setFocus(idx int) tea.Cmd {
	idx = (idx + projectFieldCount) % projectFieldCount
	m.FocusIdx = idx
	m.IDInput.Blur()
	m.PathInput.Blur()
	m.StackInput.Blur()
	m.BranchInput.Blur()

	var cmd tea.Cmd
	switch idx {
	case fieldProjectID:
		cmd = m.IDInput.Focus()
	case fieldProjectPath:
		cmd = m.PathInput.Focus()
		m.updatePathSuggestions()
	case fieldProjectStack:
		cmd = m.StackInput.Focus()
	case fieldProjectBranch:
		cmd = m.BranchInput.Focus()
	}
	if idx != fieldProjectPath {
		m.Suggestions = nil
		m.SuggestIdx = 0
	}
	return cmd
}

// Update processes keyboard events while the modal is open.
func (m *ProjectModal) Update(msg tea.KeyMsg) (*ProjectModalResult, tea.Cmd) {
	if !m.Open {
		return nil, nil
	}

	switch msg.String() {
	case "esc":
		m.Hide()
		return nil, nil

	case "ctrl+s":
		res := m.trySubmit()
		return res, nil

	case "shift+tab":
		return nil, m.setFocus(m.FocusIdx - 1)

	case "tab":
		if m.FocusIdx == fieldProjectPath && len(m.Suggestions) > 0 {
			m.applyPathSuggestion(m.Suggestions[m.SuggestIdx])
			return nil, nil
		}
		return nil, m.setFocus(m.FocusIdx + 1)

	case "up":
		if m.FocusIdx == fieldProjectPath && len(m.Suggestions) > 0 {
			m.SuggestIdx = (m.SuggestIdx - 1 + len(m.Suggestions)) % len(m.Suggestions)
			return nil, nil
		}
		return nil, m.setFocus(m.FocusIdx - 1)

	case "down":
		if m.FocusIdx == fieldProjectPath && len(m.Suggestions) > 0 {
			m.SuggestIdx = (m.SuggestIdx + 1) % len(m.Suggestions)
			return nil, nil
		}
		return nil, m.setFocus(m.FocusIdx + 1)

	case "enter":
		if m.FocusIdx < projectFieldCount-1 {
			return nil, m.setFocus(m.FocusIdx + 1)
		}
		res := m.trySubmit()
		return res, nil
	}

	var cmd tea.Cmd
	switch m.FocusIdx {
	case fieldProjectID:
		m.IDInput, cmd = m.IDInput.Update(msg)
	case fieldProjectPath:
		m.PathInput, cmd = m.PathInput.Update(msg)
		m.updatePathSuggestions()
	case fieldProjectStack:
		m.StackInput, cmd = m.StackInput.Update(msg)
	case fieldProjectBranch:
		m.BranchInput, cmd = m.BranchInput.Update(msg)
	}
	m.ErrorMsg = ""
	return nil, cmd
}

func (m *ProjectModal) trySubmit() *ProjectModalResult {
	id := strings.TrimSpace(m.IDInput.Value())
	if id == "" {
		m.ErrorMsg = "Informe o nome/ID do projeto (ex: meu-projeto)."
		m.setFocus(fieldProjectID)
		return nil
	}
	if !validProjectIDRe.MatchString(id) {
		m.ErrorMsg = "ID inválido: use apenas letras, números, '_' ou '-' (sem espaços)."
		m.setFocus(fieldProjectID)
		return nil
	}

	if m.Mode == ProjectModeCreate {
		if _, exists := m.ExistingIDs[id]; exists {
			m.ErrorMsg = fmt.Sprintf("Projeto @%s já existe.", id)
			m.setFocus(fieldProjectID)
			return nil
		}
	} else if id != m.OriginalID {
		if _, exists := m.ExistingIDs[id]; exists {
			m.ErrorMsg = fmt.Sprintf("Projeto @%s já existe.", id)
			m.setFocus(fieldProjectID)
			return nil
		}
	}

	rawPath := cleanProjectPath(m.PathInput.Value())
	if rawPath == "" {
		m.ErrorMsg = "Informe o diretório do projeto."
		m.setFocus(fieldProjectPath)
		return nil
	}
	expanded, err := config.ExpandPath(rawPath)
	if err != nil {
		m.ErrorMsg = fmt.Sprintf("Erro ao resolver caminho: %v", err)
		m.setFocus(fieldProjectPath)
		return nil
	}
	info, err := os.Stat(expanded)
	if err != nil {
		m.ErrorMsg = fmt.Sprintf("Diretório não encontrado: %s", rawPath)
		m.setFocus(fieldProjectPath)
		return nil
	}
	if !info.IsDir() {
		m.ErrorMsg = fmt.Sprintf("Caminho não é um diretório: %s", rawPath)
		m.setFocus(fieldProjectPath)
		return nil
	}

	cfg := m.BaseConfig
	cfg.Path = rawPath
	cfg.Stack = strings.TrimSpace(m.StackInput.Value())
	branch := strings.TrimSpace(m.BranchInput.Value())
	if branch == "" && m.Mode == ProjectModeCreate {
		branch = "main"
	}
	cfg.DefaultBranch = branch
	if strings.TrimSpace(cfg.DisplayName) == "" || (m.Mode == ProjectModeEdit && cfg.DisplayName == m.OriginalID) {
		cfg.DisplayName = id
	}

	res := &ProjectModalResult{
		Mode:       m.Mode,
		OriginalID: m.OriginalID,
		ID:         id,
		Config:     cfg,
	}
	m.Hide()
	return res
}

func (m *ProjectModal) updatePathSuggestions() {
	if m.dirCache == nil {
		m.dirCache = dirListCache{}
	}
	m.Suggestions = completeDirectories(m.PathInput.Value(), m.dirCache)
	if m.SuggestIdx >= len(m.Suggestions) {
		m.SuggestIdx = 0
	}
}

func (m *ProjectModal) applyPathSuggestion(chosen string) {
	m.PathInput.SetValue(chosen)
	m.PathInput.CursorEnd()
	m.ErrorMsg = ""
	m.updatePathSuggestions()
}

// CompleteDirectories returns matching directory paths for filesystem autocomplete.
// It supports absolute paths, relative paths, Windows drive prefixes (e.g. D:\),
// and ~ home expansion. Hidden directories are excluded unless the typed prefix starts with '.'.
func CompleteDirectories(input string) []string {
	return completeDirectories(input, nil)
}

// completeDirectories is CompleteDirectories reading directory listings through cache
// (nil = read the filesystem every time).
func completeDirectories(input string, cache dirListCache) []string {
	const maxSuggestions = 50
	trimmed := strings.TrimSpace(input)

	sep := string(os.PathSeparator)
	if strings.Contains(trimmed, "/") && !strings.Contains(trimmed, `\`) {
		sep = "/"
	}

	// Empty input: offer current working directory and its immediate subdirectories.
	if trimmed == "" {
		cwd, err := os.Getwd()
		if err != nil || cwd == "" {
			return nil
		}
		var out []string
		out = append(out, ensureTrailingSep(cwd, sep))
		for _, sub := range listSubdirs(cache, cwd, "") {
			out = append(out, ensureTrailingSep(filepath.Join(cwd, sub), sep))
			if len(out) >= maxSuggestions {
				break
			}
		}
		return out
	}

	tildeMode := false
	var homeDir string
	expanded := trimmed
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		h, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		tildeMode = true
		homeDir = h
		if trimmed == "~" {
			expanded = homeDir + string(os.PathSeparator)
		} else {
			expanded = filepath.Join(homeDir, trimmed[2:])
			if strings.HasSuffix(trimmed, "/") || strings.HasSuffix(trimmed, `\`) {
				expanded += string(os.PathSeparator)
			}
		}
	}

	var dirToScan, prefix string
	switch {
	case len(expanded) == 2 && expanded[1] == ':':
		// Windows drive prefix like "D:" -> scan "D:\"
		dirToScan = expanded + string(os.PathSeparator)
		prefix = ""
	case strings.HasSuffix(expanded, "/") || strings.HasSuffix(expanded, `\`):
		dirToScan = filepath.FromSlash(expanded)
		prefix = ""
	default:
		native := filepath.FromSlash(expanded)
		dirToScan = filepath.Dir(native)
		prefix = filepath.Base(native)
	}

	subdirs := listSubdirs(cache, dirToScan, prefix)
	if len(subdirs) == 0 {
		return nil
	}

	out := make([]string, 0, len(subdirs))
	for _, name := range subdirs {
		full := filepath.Join(dirToScan, name)
		formatted := full
		if tildeMode && homeDir != "" {
			if rel, err := filepath.Rel(homeDir, full); err == nil && !strings.HasPrefix(rel, "..") {
				formatted = "~" + sep + rel
			}
		}
		if sep == "/" {
			formatted = filepath.ToSlash(formatted)
		}
		out = append(out, ensureTrailingSep(formatted, sep))
		if len(out) >= maxSuggestions {
			break
		}
	}
	return out
}

// dirListCache memoizes the subdirectory names of each scanned directory while the project
// modal is open, so typing a path does not hit os.ReadDir on every keystroke.
type dirListCache map[string][]string

// readSubdirs returns every subdirectory name of dir (hidden ones included, symlinks to
// directories resolved), sorted case-insensitively.
func readSubdirs(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		isDir := entry.IsDir()
		if !isDir && entry.Type()&os.ModeSymlink != 0 {
			if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.IsDir() {
				isDir = true
			}
		}
		if isDir {
			names = append(names, name)
		}
	}
	sort.Slice(names, func(i, j int) bool {
		return strings.ToLower(names[i]) < strings.ToLower(names[j])
	})
	return names
}

func listSubdirs(cache dirListCache, dirToScan, prefix string) []string {
	var all []string
	if cache != nil {
		cached, ok := cache[dirToScan]
		if !ok {
			cached = readSubdirs(dirToScan)
			cache[dirToScan] = cached
		}
		all = cached
	} else {
		all = readSubdirs(dirToScan)
	}

	lowerPrefix := strings.ToLower(prefix)
	showHidden := strings.HasPrefix(prefix, ".")
	var names []string
	for _, name := range all {
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		if lowerPrefix != "" && !strings.HasPrefix(strings.ToLower(name), lowerPrefix) {
			continue
		}
		names = append(names, name)
	}
	return names
}

func ensureTrailingSep(p, sep string) string {
	if strings.HasSuffix(p, "/") || strings.HasSuffix(p, `\`) {
		return p
	}
	return p + sep
}

func cleanProjectPath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if p == "~" || p == "~/" || p == `~\` {
		return "~"
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		for len(p) > 2 && (strings.HasSuffix(p, "/") || strings.HasSuffix(p, `\`)) {
			p = p[:len(p)-1]
		}
		return p
	}
	return filepath.Clean(p)
}

// View renders the centered add/edit project modal.
func (m *ProjectModal) View(theme panes.Theme) string {
	title := "Novo Projeto"
	if m.Mode == ProjectModeEdit {
		title = fmt.Sprintf("Editar Projeto (@%s)", m.OriginalID)
	}

	var b strings.Builder
	b.WriteString(theme.PaneTitleFocus.Render(title))
	b.WriteString("\n\n")

	renderField := func(idx int, label string, in textinput.Model) {
		lblStyle := theme.ItemMuted
		prefix := "  "
		if m.FocusIdx == idx {
			lblStyle = theme.PaneTitleFocus
			prefix = "▸ "
		}
		b.WriteString(lblStyle.Render(prefix+label) + "\n")
		b.WriteString("  " + in.View() + "\n")
	}

	renderField(fieldProjectID, "Nome / ID (@projeto):", m.IDInput)
	b.WriteByte('\n')
	renderField(fieldProjectPath, "Diretório:", m.PathInput)

	if m.FocusIdx == fieldProjectPath && len(m.Suggestions) > 0 {
		b.WriteString(theme.ItemMuted.Render(fmt.Sprintf("  Autocomplete de diretórios (%d/%d — ↑/↓ navegar, Tab completar):", m.SuggestIdx+1, len(m.Suggestions))) + "\n")
		const maxShow = 6
		start := 0
		if len(m.Suggestions) > maxShow && m.SuggestIdx >= maxShow {
			start = m.SuggestIdx - maxShow + 1
		}
		end := start + maxShow
		if end > len(m.Suggestions) {
			end = len(m.Suggestions)
		}
		innerW := m.width - 10
		if innerW < 24 {
			innerW = 24
		}
		for i := start; i < end; i++ {
			s := m.Suggestions[i]
			if i == m.SuggestIdx {
				line := "  ▸ " + s
				b.WriteString(theme.ItemSelected.Width(innerW).Render(panes.Truncate(line, innerW)) + "\n")
			} else {
				line := "    " + s
				b.WriteString(theme.ItemNormal.Render(panes.Truncate(line, innerW)) + "\n")
			}
		}
	}

	b.WriteByte('\n')
	renderField(fieldProjectStack, "Stack (opcional):", m.StackInput)
	b.WriteByte('\n')
	renderField(fieldProjectBranch, "Branch padrão (opcional):", m.BranchInput)

	if m.ErrorMsg != "" {
		b.WriteByte('\n')
		b.WriteString(theme.ErrorText.Render("✗ "+m.ErrorMsg) + "\n")
	}

	b.WriteByte('\n')
	b.WriteString(lipgloss.JoinHorizontal(
		lipgloss.Left,
		theme.FormatKeyHint("Tab", "Completar / Próx."),
		"  ",
		theme.FormatKeyHint("Enter", "Avançar / Salvar"),
		"  ",
		theme.FormatKeyHint("Ctrl+S", "Salvar"),
		"  ",
		theme.FormatKeyHint("Esc", "Cancelar"),
	))

	return theme.ModalBox.Width(m.width).Render(b.String())
}

// DeleteProjectModal confirms removing a project entry from projects.yaml.
type DeleteProjectModal struct {
	Open      bool
	ProjectID string
	Path      string
	width     int
}

// NewDeleteProjectModal creates a confirmation dialog for project deletion.
func NewDeleteProjectModal() *DeleteProjectModal {
	return &DeleteProjectModal{width: 64}
}

// Show opens the delete confirmation dialog for the given project.
func (m *DeleteProjectModal) Show(id, path string) {
	m.Open = true
	m.ProjectID = id
	m.Path = path
}

// Hide closes the delete confirmation dialog.
func (m *DeleteProjectModal) Hide() {
	m.Open = false
	m.ProjectID = ""
	m.Path = ""
}

// SetWidth adjusts the modal width for the current terminal size.
func (m *DeleteProjectModal) SetWidth(termWidth int) {
	w := termWidth - 14
	if w > 68 {
		w = 68
	}
	if w < 42 {
		w = 42
	}
	m.width = w
}

// Update handles confirmation keys. Returns (confirmed, handled).
func (m *DeleteProjectModal) Update(msg tea.KeyMsg) (confirmed bool, handled bool) {
	if !m.Open {
		return false, false
	}
	switch msg.String() {
	case "y", "Y", "enter":
		m.Hide()
		return true, true
	case "n", "N", "esc":
		m.Hide()
		return false, true
	}
	return false, true
}

// View renders the delete confirmation dialog.
func (m *DeleteProjectModal) View(theme panes.Theme) string {
	var b strings.Builder
	b.WriteString(theme.ErrorText.Render("Excluir Projeto"))
	b.WriteString("\n\n")
	b.WriteString(fmt.Sprintf("Deseja excluir o projeto %s?\n", theme.PaneTitleFocus.Render("@"+m.ProjectID)))
	if m.Path != "" {
		b.WriteString(theme.ItemMuted.Render("Diretório: "+m.Path) + "\n")
	}
	b.WriteString("\n")
	b.WriteString(theme.ItemMuted.Render("Remove apenas o registro de projects.yaml (nenhum arquivo do repo será apagado).") + "\n\n")
	b.WriteString(lipgloss.JoinHorizontal(
		lipgloss.Left,
		theme.FormatKeyHint("y/Enter", "Confirmar exclusão"),
		"  ",
		theme.FormatKeyHint("n/Esc", "Cancelar"),
	))
	return theme.ModalBox.Width(m.width).Render(b.String())
}
