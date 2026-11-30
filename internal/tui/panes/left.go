package panes

import (
	"fmt"
	"sort"
	"strings"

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

func (p *DemandListPane) useTwoLineCards(paneHeight int) bool {
	// Inner height excluding bottom hairline border (1) and title line (1).
	avail := paneHeight - 2
	return avail >= 6
}

// View renders the [1] Demandas Atelier Noir sidebar section.
func (p *DemandListPane) View(theme Theme, width, height int, focused bool, activeRunID string) string {
	// SidebarSection has right border (1), bottom border (1), horizontal padding (2).
	innerW := maxInt(12, width-3)
	innerH := maxInt(2, height-1)

	titleStyle := theme.PaneTitle
	marker := theme.AccentBarDim.Render(" ")
	if focused {
		titleStyle = theme.PaneTitleFocus
		marker = theme.AccentBar.Render("▎")
	}

	var lines []string
	headerLeft := marker + " " + titleStyle.Render("[1] Demandas")
	headerRight := theme.ItemMuted.Render(fmt.Sprintf("(%d)", len(p.Runs)))
	lines = append(lines, alignLeftRight(headerLeft, headerRight, innerW))

	availRows := maxInt(1, innerH-1)
	twoLine := p.useTwoLineCards(height)
	maxItems := availRows
	if twoLine {
		maxItems = maxInt(1, availRows/2)
	}

	if len(p.Runs) == 0 {
		lines = append(lines, theme.ItemMuted.Render("  Nenhuma demanda. Pressione [n]."))
	} else {
		start := visibleStart(p.Selected, len(p.Runs), maxItems)
		end := minInt(len(p.Runs), start+maxItems)
		for i := start; i < end; i++ {
			r := p.Runs[i]
			selected := i == p.Selected

			bar := " "
			if selected {
				bar = theme.AccentBar.Render("▎")
			}

			runPrefix := ""
			if r.RunID == activeRunID {
				runPrefix = "▶ "
			}

			if twoLine {
				// Line 1: indicator + glyph + slug
				label := runPrefix + shortRunSlug(r.RunID)
				textW := maxInt(6, innerW-5)
				glyph := shortStateGlyph(r.State)
				row1Plain := fmt.Sprintf(" %s %s", glyph, Truncate(label, textW))

				// Line 2: @projects + mini progress bar
				projs := formatProjectTags(r.Projects)
				prog := theme.MiniProgressBar(r.State)
				projMaxW := maxInt(4, innerW-11)
				projStr := Truncate(projs, projMaxW)

				if selected {
					styledRow1 := bar + theme.ItemSelected.Width(maxInt(1, innerW-1)).Render(row1Plain)
					row2Content := "   " + theme.ItemMuted.Render(projStr)
					gap := maxInt(1, innerW-1-lipgloss.Width(row2Content)-lipgloss.Width(prog))
					styledRow2 := bar + theme.ItemSelected.Width(maxInt(1, innerW-1)).Render(row2Content+strings.Repeat(" ", gap)+prog)
					lines = append(lines, styledRow1, styledRow2)
				} else {
					styledRow1 := bar + " " + theme.StateGlyphStyled(r.State) + " " + theme.ItemNormal.Render(Truncate(label, textW))
					row2Left := "   " + theme.ItemMuted.Render(projStr)
					styledRow2 := alignLeftRight(row2Left, prog, innerW)
					lines = append(lines, styledRow1, styledRow2)
				}
			} else {
				line := fmt.Sprintf(" %s%s %s", runPrefix, shortStateGlyph(r.State), shortRunLabel(r.RunID))
				if selected {
					lines = append(lines, bar+theme.ItemSelected.Width(maxInt(1, innerW-1)).Render(Truncate(line, maxInt(1, innerW-1))))
				} else {
					styled := "  " + theme.StateGlyphStyled(r.State) + " " + theme.ItemNormal.Render(Truncate(runPrefix+shortRunLabel(r.RunID), maxInt(4, innerW-4)))
					lines = append(lines, styled)
				}
			}
		}
	}

	content := strings.Join(lines, "\n")
	return theme.SidebarSection.Width(maxInt(12, width-1)).Height(innerH).Render(content)
}

// ProjectItem pairs a project ID with its configuration for stable sorted rendering.
type ProjectItem struct {
	ID     string
	Config config.ProjectConfig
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
		p.Items = append(p.Items, ProjectItem{ID: id, Config: pf.Projects[id]})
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

// View renders the [2] Projetos (@) Atelier Noir sidebar section.
func (p *ProjectListPane) View(theme Theme, width, height int, focused bool) string {
	innerW := maxInt(12, width-3)
	innerH := maxInt(2, height-1)

	titleStyle := theme.PaneTitle
	marker := theme.AccentBarDim.Render(" ")
	if focused {
		titleStyle = theme.PaneTitleFocus
		marker = theme.AccentBar.Render("▎")
	}

	var lines []string
	headerLeft := marker + " " + titleStyle.Render("[2] Projetos (@)")
	headerRight := theme.ItemMuted.Render(fmt.Sprintf("(%d)", len(p.Items)))
	lines = append(lines, alignLeftRight(headerLeft, headerRight, innerW))

	maxItems := maxInt(1, innerH-1)
	if len(p.Items) == 0 {
		lines = append(lines, theme.ItemMuted.Render("  Nenhum projeto. [a] novo."))
	} else {
		start := visibleStart(p.Selected, len(p.Items), maxItems)
		end := minInt(len(p.Items), start+maxItems)
		for i := start; i < end; i++ {
			it := p.Items[i]
			stack := it.Config.Stack
			if stack == "" {
				stack = "-"
			}
			if i == p.Selected {
				bar := theme.AccentBar.Render("▎")
				row := fmt.Sprintf(" @%s (%s)", it.ID, stack)
				lines = append(lines, bar+theme.ItemSelected.Width(maxInt(1, innerW-1)).Render(Truncate(row, maxInt(1, innerW-1))))
			} else {
				left := "  " + theme.PaneTitleFocus.Render("@"+Truncate(it.ID, maxInt(4, innerW-12)))
				right := theme.ItemMuted.Render(Truncate(stack, 10))
				lines = append(lines, alignLeftRight(left, right, innerW))
			}
		}
	}

	content := strings.Join(lines, "\n")
	return theme.SidebarSection.Width(maxInt(12, width-1)).Height(innerH).Render(content)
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

// View renders the [3] Agentes & Modelos Atelier Noir sidebar section.
func (p *AgentListPane) View(theme Theme, width, height int, focused bool) string {
	innerW := maxInt(12, width-3)
	innerH := maxInt(2, height)

	titleStyle := theme.PaneTitle
	marker := theme.AccentBarDim.Render(" ")
	if focused {
		titleStyle = theme.PaneTitleFocus
		marker = theme.AccentBar.Render("▎")
	}

	var lines []string
	lines = append(lines, marker+" "+titleStyle.Render("[3] Agentes & Modelos"))

	maxItems := maxInt(1, innerH-1)
	if len(p.Items) == 0 {
		lines = append(lines, theme.ItemMuted.Render("  Nenhum agente configurado"))
	} else {
		start := visibleStart(p.Selected, len(p.Items), maxItems)
		end := minInt(len(p.Items), start+maxItems)
		for i := start; i < end; i++ {
			it := p.Items[i]
			mark := " "
			if it.Name == p.ActiveAgent {
				mark = "★"
			}
			models := fmt.Sprintf("%s/%s", it.Config.Models.Orchestrator, it.Config.Models.Executor)
			if i == p.Selected {
				bar := theme.AccentBar.Render("▎")
				line := fmt.Sprintf(" %s %s (%s)", mark, it.Name, models)
				lines = append(lines, bar+theme.ItemSelected.Width(maxInt(1, innerW-1)).Render(Truncate(line, maxInt(1, innerW-1))))
			} else if !it.Config.Enabled {
				lines = append(lines, theme.ItemMuted.Render(Truncate(fmt.Sprintf("  %s %s (%s)", mark, it.Name, models), innerW)))
			} else {
				star := " "
				if it.Name == p.ActiveAgent {
					star = theme.BadgeWarn.Render("★")
				}
				left := "  " + star + " " + theme.ItemNormal.Render(it.Name)
				right := theme.ItemMuted.Render(Truncate(models, maxInt(4, innerW-lipgloss.Width(left)-1)))
				lines = append(lines, alignLeftRight(left, right, innerW))
			}
		}
	}

	content := strings.Join(lines, "\n")
	return theme.SidebarLast.Width(maxInt(12, width-1)).Height(innerH).Render(content)
}

// SelectAtVisibleRow selects the item displayed at 0-based rowOffset inside the pane (after title).
func (p *DemandListPane) SelectAtVisibleRow(rowOffset, paneHeight int) bool {
	if len(p.Runs) == 0 || rowOffset < 0 {
		return false
	}
	availRows := maxInt(1, paneHeight-2)
	twoLine := p.useTwoLineCards(paneHeight)
	itemRow := rowOffset
	maxItems := availRows
	if twoLine {
		itemRow = rowOffset / 2
		maxItems = maxInt(1, availRows/2)
	}
	start := visibleStart(p.Selected, len(p.Runs), maxItems)
	idx := start + itemRow
	if idx < 0 || idx >= len(p.Runs) {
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

func alignLeftRight(left, right string, width int) string {
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	if lw+rw+1 >= width {
		return left
	}
	return left + strings.Repeat(" ", width-lw-rw) + right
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
