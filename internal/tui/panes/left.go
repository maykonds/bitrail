package panes

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"koda/internal/config"
	"koda/internal/store"
)

// LeftPaneID identifies one of the three stacked panes in the left column.
type LeftPaneID int

const (
	PaneDemands LeftPaneID = iota
	PaneProjects
	PaneAgents
)

// DemandListPane renders [1] Demandas in Atelier Noir style.
type DemandListPane struct {
	Runs     []store.RunMeta
	Selected int
	// ActiveGlyph replaces the state glyph of the running demand (spinner frame), set per render.
	ActiveGlyph string
}

// Move adjusts the selection cursor by delta.
func (p *DemandListPane) Move(delta int) {
	if len(p.Runs) == 0 {
		p.Selected = 0
		return
	}
	p.Selected = Clamp(p.Selected+delta, 0, len(p.Runs)-1)
}

// Current returns the currently selected RunMeta, or nil if empty.
func (p *DemandListPane) Current() *store.RunMeta {
	if len(p.Runs) == 0 || p.Selected < 0 || p.Selected >= len(p.Runs) {
		return nil
	}
	r := p.Runs[p.Selected]
	return &r
}

// SelectByID selects a run by its RunID if present.
func (p *DemandListPane) SelectByID(runID string) {
	for i, r := range p.Runs {
		if r.RunID == runID {
			p.Selected = i
			return
		}
	}
	if p.Selected >= len(p.Runs) && len(p.Runs) > 0 {
		p.Selected = len(p.Runs) - 1
	}
}

// demandDetailRows is the height of the selected-demand detail block (divider + 3 lines).
const demandDetailRows = 4

// listLayout returns how many demand rows fit in a pane of paneHeight and whether the
// selected-demand detail block is shown below the list.
func (p *DemandListPane) listLayout(paneHeight int) (maxItems int, showDetail bool) {
	avail := maxInt(1, paneHeight-2) // top + bottom border
	if len(p.Runs) > 0 && avail-demandDetailRows >= minInt(len(p.Runs), 3) {
		return avail - demandDetailRows, true
	}
	return avail, false
}

// View renders the [1] Demandas pane (Painéis layout): one row per demand plus a detail block.
func (p *DemandListPane) View(theme Theme, width, height int, focused bool, activeRunID string) string {
	innerW := maxInt(8, width-2)
	maxItems, showDetail := p.listLayout(height)

	var rows []string
	if len(p.Runs) == 0 {
		rows = append(rows,
			"",
			BoxRow(StyleOnBG(ColorSubtext, ColorBG, false).Render(" Nenhuma demanda ainda."), innerW, ColorBG),
			BoxRow(StyleOnBG(ColorBG, ColorBG, false).Render(" ")+Keycap("n")+StyleOnBG(ColorMuted, ColorBG, false).Render(" criar a primeira"), innerW, ColorBG),
		)
	}
	start := visibleStart(p.Selected, len(p.Runs), maxItems)
	end := minInt(len(p.Runs), start+maxItems)
	for i := start; i < end; i++ {
		r := p.Runs[i]
		selected := i == p.Selected
		rowBG := listRowBG(selected, focused)

		glyph := theme.StateGlyphOn(r.State, rowBG)
		if r.RunID == activeRunID && p.ActiveGlyph != "" {
			glyph = StyleOnBG(ColorInfo, rowBG, true).Render(p.ActiveGlyph)
		}
		slugFG := ColorSubtext
		if selected {
			slugFG = ColorText
		}
		slug := StyleOnBG(slugFG, rowBG, selected).Render(Truncate(shortRunSlug(r.RunID), maxInt(4, innerW-13)))
		left := glyph + StyleOnBG(rowBG, rowBG, false).Render(" ") + slug
		rows = append(rows, BoxRowLR(left, theme.MiniProgressBarOn(r.State, rowBG)+StyleOnBG(rowBG, rowBG, false).Render(" "), innerW, rowBG))
	}

	if showDetail {
		for len(rows) < maxItems {
			rows = append(rows, "")
		}
		if cur := p.Current(); cur != nil {
			rows = append(rows, BoxDividerRow)
			meta := shortRunSeq(cur.RunID)
			if ago := humanAgo(cur.UpdatedAt); ago != "" {
				meta += " · " + ago
			}
			agent := ""
			if cur.Agent != "" {
				agent = cur.Agent
				if cur.OrchestratorModel != "" {
					agent += " " + cur.OrchestratorModel + "→" + cur.ExecutorModel
				}
			}
			rows = append(rows,
				BoxRowLR(StyleOnBG(ColorMuted, ColorBG, false).Render(meta), theme.StateBadge(cur.State), innerW, ColorBG),
				BoxRow(StyleOnBG(ColorAccent, ColorBG, false).Render(Truncate(formatProjectTags(cur.Projects), innerW-2)), innerW, ColorBG),
				BoxRow(StyleOnBG(ColorMuted, ColorBG, false).Render(Truncate(agent, innerW-2)), innerW, ColorBG),
			)
		}
	}

	right := fmt.Sprintf("%d", len(p.Runs))
	if len(p.Runs) > 0 {
		right = fmt.Sprintf("%d/%d", p.Selected+1, len(p.Runs))
	}
	return RenderBox(width, height, paneBorder(focused), BoxTitle("1", "Demandas", focused), BoxLabel(right, focused), rows)
}

// paneBorder returns the border color for a focused/unfocused pane.
func paneBorder(focused bool) lipgloss.Color {
	if focused {
		return ColorAccent
	}
	return ColorHairline
}

// listRowBG returns the background for a list row (selected rows are highlighted; brighter when focused).
func listRowBG(selected, focused bool) lipgloss.Color {
	switch {
	case selected && focused:
		return ColorAccentSoft
	case selected:
		return ColorSurfaceAlt
	default:
		return ColorBG
	}
}

func humanAgo(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "agora"
	case d < time.Hour:
		return fmt.Sprintf("há %d min", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("há %d h", int(d.Hours()))
	default:
		return fmt.Sprintf("há %d d", int(d.Hours()/24))
	}
}

// ProjectItem pairs a project ID with its configuration for stable sorted rendering.
type ProjectItem struct {
	ID      string
	Config  config.ProjectConfig
	HasKoda bool // project root contains a .koda/ memory directory (resolved once on load)
}

// ProjectListPane renders [2] Projetos (@).
type ProjectListPane struct {
	Items    []ProjectItem
	Selected int
}

// SetProjects populates the pane from a ProjectsFile in sorted ID order.
func (p *ProjectListPane) SetProjects(pf *config.ProjectsFile) {
	p.Items = nil
	if pf == nil {
		p.Selected = 0
		return
	}
	ids := make([]string, 0, len(pf.Projects))
	for id := range pf.Projects {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		pc := pf.Projects[id]
		p.Items = append(p.Items, ProjectItem{ID: id, Config: pc, HasKoda: hasKodaDir(pc.Path)})
	}
	if p.Selected >= len(p.Items) && len(p.Items) > 0 {
		p.Selected = len(p.Items) - 1
	}
}

// Move adjusts the selection cursor by delta.
func (p *ProjectListPane) Move(delta int) {
	if len(p.Items) == 0 {
		p.Selected = 0
		return
	}
	p.Selected = Clamp(p.Selected+delta, 0, len(p.Items)-1)
}

// Current returns the currently selected ProjectItem, or nil.
func (p *ProjectListPane) Current() *ProjectItem {
	if len(p.Items) == 0 || p.Selected < 0 || p.Selected >= len(p.Items) {
		return nil
	}
	it := p.Items[p.Selected]
	return &it
}

// SelectByID moves selection to the project with the given ID if present.
func (p *ProjectListPane) SelectByID(id string) {
	for i, it := range p.Items {
		if it.ID == id {
			p.Selected = i
			return
		}
	}
	if p.Selected >= len(p.Items) && len(p.Items) > 0 {
		p.Selected = len(p.Items) - 1
	}
}

// View renders the [2] Projetos pane (Painéis layout).
func (p *ProjectListPane) View(theme Theme, width, height int, focused bool) string {
	innerW := maxInt(8, width-2)
	maxItems := maxInt(1, height-2)

	var rows []string
	if len(p.Items) == 0 {
		rows = append(rows, BoxRow(StyleOnBG(ColorMuted, ColorBG, false).Render("Nenhum projeto. ")+Keycap("a")+StyleOnBG(ColorMuted, ColorBG, false).Render(" novo"), innerW, ColorBG))
	}
	start := visibleStart(p.Selected, len(p.Items), maxItems)
	end := minInt(len(p.Items), start+maxItems)
	for i := start; i < end; i++ {
		it := p.Items[i]
		selected := i == p.Selected
		rowBG := listRowBG(selected, focused)
		stack := it.Config.Stack
		if stack == "" {
			stack = "-"
		}
		mark := StyleOnBG(ColorDim, rowBG, true).Render("○")
		if it.HasKoda {
			mark = StyleOnBG(ColorOK, rowBG, true).Render("✓")
		}
		right := StyleOnBG(ColorMuted, rowBG, false).Render(fmt.Sprintf("%-8s ", Truncate(stack, 8))) + mark
		left := StyleOnBG(ColorAccent, rowBG, selected).Render("@" + Truncate(it.ID, maxInt(4, innerW-15)))
		rows = append(rows, BoxRowLR(left, right, innerW, rowBG))
	}
	return RenderBox(width, height, paneBorder(focused), BoxTitle("2", "Projetos", focused), BoxLabel(fmt.Sprintf("%d", len(p.Items)), focused), rows)
}

func hasKodaDir(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	abs, err := config.ExpandPath(path)
	if err != nil {
		return false
	}
	fi, err := os.Stat(filepath.Join(abs, ".koda"))
	return err == nil && fi.IsDir()
}

// AgentItem pairs an agent name with its configuration for sorted rendering.
type AgentItem struct {
	Name   string
	Config config.AgentConfig
}

// AgentListPane renders [3] Agentes & Modelos.
type AgentListPane struct {
	Items       []AgentItem
	Selected    int
	ActiveAgent string
}

// SetConfig populates the pane from config.Config in sorted name order.
func (p *AgentListPane) SetConfig(cfg *config.Config) {
	p.Items = nil
	if cfg == nil {
		p.Selected = 0
		p.ActiveAgent = ""
		return
	}
	p.ActiveAgent = cfg.ActiveAgent
	names := make([]string, 0, len(cfg.Agents))
	for name := range cfg.Agents {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p.Items = append(p.Items, AgentItem{Name: name, Config: cfg.Agents[name]})
	}
	if p.Selected >= len(p.Items) && len(p.Items) > 0 {
		p.Selected = len(p.Items) - 1
	}
}

// Move adjusts the selection cursor by delta.
func (p *AgentListPane) Move(delta int) {
	if len(p.Items) == 0 {
		p.Selected = 0
		return
	}
	p.Selected = Clamp(p.Selected+delta, 0, len(p.Items)-1)
}

// Current returns the currently selected AgentItem, or nil.
func (p *AgentListPane) Current() *AgentItem {
	if len(p.Items) == 0 || p.Selected < 0 || p.Selected >= len(p.Items) {
		return nil
	}
	it := p.Items[p.Selected]
	return &it
}

// View renders the [3] Agentes pane (Painéis layout).
func (p *AgentListPane) View(theme Theme, width, height int, focused bool) string {
	innerW := maxInt(8, width-2)
	maxItems := maxInt(1, height-2)

	var rows []string
	if len(p.Items) == 0 {
		rows = append(rows, BoxRow(StyleOnBG(ColorMuted, ColorBG, false).Render("Nenhum agente configurado"), innerW, ColorBG))
	}
	start := visibleStart(p.Selected, len(p.Items), maxItems)
	end := minInt(len(p.Items), start+maxItems)
	for i := start; i < end; i++ {
		it := p.Items[i]
		selected := i == p.Selected
		active := it.Name == p.ActiveAgent
		rowBG := listRowBG(selected, focused)

		star := StyleOnBG(rowBG, rowBG, false).Render(" ")
		if active {
			star = StyleOnBG(ColorWarn, rowBG, true).Render("★")
		}
		nameFG := ColorSubtext
		switch {
		case !it.Config.Enabled:
			nameFG = ColorDim
		case active || selected:
			nameFG = ColorText
		}
		left := star + StyleOnBG(nameFG, rowBG, active || selected).Render(" "+it.Name)
		modelFG := ColorMuted
		if !it.Config.Enabled {
			modelFG = ColorDim
		}
		models := fmt.Sprintf("%s/%s", it.Config.Models.Orchestrator, it.Config.Models.Executor)
		right := StyleOnBG(modelFG, rowBG, false).Render(Truncate(models, maxInt(4, innerW-lipgloss.Width(left)-4)))
		rows = append(rows, BoxRowLR(left, right, innerW, rowBG))
	}
	return RenderBox(width, height, paneBorder(focused), BoxTitle("3", "Agentes", focused), BoxLabel("enter ativa", focused), rows)
}

// SelectAtVisibleRow selects the demand displayed at 0-based rowOffset below the pane's top border.
func (p *DemandListPane) SelectAtVisibleRow(rowOffset, paneHeight int) bool {
	if len(p.Runs) == 0 || rowOffset < 0 {
		return false
	}
	maxItems, _ := p.listLayout(paneHeight)
	if rowOffset >= maxItems {
		return false
	}
	idx := visibleStart(p.Selected, len(p.Runs), maxItems) + rowOffset
	if idx >= len(p.Runs) {
		return false
	}
	p.Selected = idx
	return true
}

func shortRunLabel(runID string) string {
	// Compact "2026-11-30_01-my-demand-slug" -> "11-30 #01 my-demand-slug" for narrow sidebars.
	if len(runID) > 14 && runID[4] == '-' && runID[7] == '-' && runID[10] == '_' {
		datePart := runID[5:10]
		rest := runID[11:]
		if dash := strings.IndexByte(rest, '-'); dash > 0 && dash <= 3 {
			return fmt.Sprintf("%s #%s %s", datePart, rest[:dash], rest[dash+1:])
		}
	}
	return runID
}

func shortRunSeq(runID string) string {
	// Extract "#01" from "2026-11-30_01-my-demand-slug" to differentiate runs with similar slugs.
	if len(runID) > 14 && runID[4] == '-' && runID[7] == '-' && runID[10] == '_' {
		rest := runID[11:]
		if dash := strings.IndexByte(rest, '-'); dash > 0 && dash <= 3 {
			return "#" + rest[:dash]
		}
	}
	return ""
}

func shortRunSlug(runID string) string {
	// Extract "my-demand-slug" from "2026-11-30_01-my-demand-slug" for clean 2-line cards.
	if len(runID) > 14 && runID[4] == '-' && runID[7] == '-' && runID[10] == '_' {
		rest := runID[11:]
		if dash := strings.IndexByte(rest, '-'); dash > 0 && dash <= 3 && dash+1 < len(rest) {
			return rest[dash+1:]
		}
	}
	return runID
}

func formatProjectTags(projects []string) string {
	if len(projects) == 0 {
		return "@-"
	}
	tags := make([]string, len(projects))
	for i, p := range projects {
		tags[i] = "@" + p
	}
	return strings.Join(tags, " ")
}

func shortStateGlyph(st store.RunState) string {
	switch st {
	case store.StateDone:
		return "✓"
	case store.StateAwaitingAnswers, store.StateAwaitingSpecApproval, store.StateAwaitingDeliveryApproval:
		return "?"
	case store.StateEscalated, store.StateError:
		return "!"
	case store.StateCancelled:
		return "⊘"
	default:
		return "●"
	}
}

func visibleStart(selected, total, maxVisible int) int {
	if total <= maxVisible || selected < maxVisible {
		return 0
	}
	start := selected - maxVisible + 1
	if start+maxVisible > total {
		start = total - maxVisible
	}
	if start < 0 {
		return 0
	}
	return start
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
