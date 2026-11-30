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
	// Inner height excluding bottom hairline border (1), top padding (1), and title line (1).
	avail := paneHeight - 3
	return avail >= 6
}

// View renders the [1] Demandas Atelier Noir sidebar section.
func (p *DemandListPane) View(theme Theme, width, height int, focused bool, activeRunID string) string {
	// SidebarSection has right border (1), bottom border (1), left/right padding (2), top padding (1).
	innerW := maxInt(12, width-3)
	innerH := maxInt(2, height-1)

	bg := ColorSidebarBG
	titleFG := ColorMuted
	if focused {
		titleFG = ColorAccent
	}
	marker := StyleOnBG(ColorDim, bg, false).Render(" ")
	if focused {
		marker = StyleOnBG(ColorAccent, bg, true).Render("▎")
	}

	var lines []string
	headerLeft := marker + StyleOnBG(titleFG, bg, true).Render(" [1] Demandas")
	headerRight := StyleOnBG(ColorMuted, bg, false).Render(fmt.Sprintf("(%d)", len(p.Runs)))
	lines = append(lines, alignOnBG(headerLeft, headerRight, innerW, bg))

	// Available item rows inside innerH after top padding (1) + header (1).
	availRows := maxInt(1, innerH-2)
	twoLine := p.useTwoLineCards(height)
	maxItems := availRows
	if twoLine {
		maxItems = maxInt(1, availRows/2)
	}

	if len(p.Runs) == 0 {
		lines = append(lines, StyleOnBG(ColorMuted, bg, false).Width(innerW).Render("  Nenhuma demanda. [n] nova."))
	} else {
		start := visibleStart(p.Selected, len(p.Runs), maxItems)
		end := minInt(len(p.Runs), start+maxItems)
		for i := start; i < end; i++ {
			r := p.Runs[i]
			selected := i == p.Selected

			rowBG := bg
			barChar := " "
			barFG := ColorDim
			if selected {
				if focused {
					rowBG = ColorAccentSoft
					barChar = "▎"
					barFG = ColorAccent
				} else {
					rowBG = ColorSurface
					barChar = "│"
					barFG = ColorMuted
				}
			}

			bar := StyleOnBG(barFG, rowBG, focused && selected).Render(barChar)
			sp := StyleOnBG(ColorText, rowBG, false).Render(" ")

			runPrefix := ""
			if r.RunID == activeRunID {
				runPrefix = "▶ "
			}

			if twoLine {
				// Line 1: bar + glyph + slug
				slug := runPrefix + shortRunSlug(r.RunID)
				textW := maxInt(6, innerW-5)
				glyph := theme.StateGlyphOn(r.State, rowBG)
				titleText := StyleOnBG(ColorText, rowBG, selected).Render(Truncate(slug, textW))
				row1 := alignOnBG(bar+sp+glyph+sp+titleText, "", innerW, rowBG)

				// Line 2: bar + #seq · @projects + sleek thin progress bar (━━━───)
				seq := shortRunSeq(r.RunID)
				projs := formatProjectTags(r.Projects)
				metaText := projs
				if seq != "" {
					metaText = seq + " · " + projs
				}
				prog := theme.MiniProgressBarOn(r.State, rowBG)
				metaMaxW := maxInt(4, innerW-11)
				metaFG := ColorMuted
				if selected && focused {
					metaFG = ColorSubtext
				}
				metaStyled := bar + StyleOnBG(metaFG, rowBG, false).Render("   "+Truncate(metaText, metaMaxW))
				row2 := alignOnBG(metaStyled, prog, innerW, rowBG)

				lines = append(lines, row1, row2)
			} else {
				glyph := theme.StateGlyphOn(r.State, rowBG)
				lbl := StyleOnBG(ColorText, rowBG, selected).Render(Truncate(runPrefix+shortRunLabel(r.RunID), maxInt(4, innerW-5)))
				lines = append(lines, alignOnBG(bar+sp+glyph+sp+lbl, "", innerW, rowBG))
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

	bg := ColorSidebarBG
	titleFG := ColorMuted
	marker := StyleOnBG(ColorDim, bg, false).Render(" ")
	if focused {
		titleFG = ColorAccent
		marker = StyleOnBG(ColorAccent, bg, true).Render("▎")
	}

	var lines []string
	headerLeft := marker + StyleOnBG(titleFG, bg, true).Render(" [2] Projetos (@)")
	headerRight := StyleOnBG(ColorMuted, bg, false).Render(fmt.Sprintf("(%d)", len(p.Items)))
	lines = append(lines, alignOnBG(headerLeft, headerRight, innerW, bg))

	maxItems := maxInt(1, innerH-2)
	if len(p.Items) == 0 {
		lines = append(lines, StyleOnBG(ColorMuted, bg, false).Width(innerW).Render("  Nenhum projeto. [a] novo."))
	} else {
		start := visibleStart(p.Selected, len(p.Items), maxItems)
		end := minInt(len(p.Items), start+maxItems)
		for i := start; i < end; i++ {
			it := p.Items[i]
			stack := it.Config.Stack
			if stack == "" {
				stack = "-"
			}
			selected := i == p.Selected
			rowBG := bg
			barChar := " "
			barFG := ColorDim
			if selected && focused {
				rowBG = ColorAccentSoft
				barChar = "▎"
				barFG = ColorAccent
			} else if selected {
				rowBG = ColorSurface
				barChar = "│"
				barFG = ColorMuted
			}

			bar := StyleOnBG(barFG, rowBG, focused && selected).Render(barChar)
			left := bar + StyleOnBG(ColorAccent, rowBG, selected).Render(" @"+Truncate(it.ID, maxInt(4, innerW-12)))
			right := StyleOnBG(ColorMuted, rowBG, false).Render(Truncate(stack, 10))
			lines = append(lines, alignOnBG(left, right, innerW, rowBG))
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

	bg := ColorSidebarBG
	titleFG := ColorMuted
	marker := StyleOnBG(ColorDim, bg, false).Render(" ")
	if focused {
		titleFG = ColorAccent
		marker = StyleOnBG(ColorAccent, bg, true).Render("▎")
	}

	var lines []string
	lines = append(lines, alignOnBG(marker+StyleOnBG(titleFG, bg, true).Render(" [3] Agentes & Modelos"), "", innerW, bg))

	maxItems := maxInt(1, innerH-2)
	if len(p.Items) == 0 {
		lines = append(lines, StyleOnBG(ColorMuted, bg, false).Width(innerW).Render("  Nenhum agente configurado"))
	} else {
		start := visibleStart(p.Selected, len(p.Items), maxItems)
		end := minInt(len(p.Items), start+maxItems)
		for i := start; i < end; i++ {
			it := p.Items[i]
			selected := i == p.Selected
			rowBG := bg
			barChar := " "
			barFG := ColorDim
			if selected && focused {
				rowBG = ColorAccentSoft
				barChar = "▎"
				barFG = ColorAccent
			} else if selected {
				rowBG = ColorSurface
				barChar = "│"
				barFG = ColorMuted
			}

			bar := StyleOnBG(barFG, rowBG, focused && selected).Render(barChar)
			star := StyleOnBG(ColorDim, rowBG, false).Render("  ")
			if it.Name == p.ActiveAgent {
				star = StyleOnBG(ColorWarn, rowBG, true).Render(" ★")
			}

			nameFG := ColorText
			if !it.Config.Enabled {
				nameFG = ColorMuted
			}
			left := bar + star + StyleOnBG(nameFG, rowBG, selected).Render(" "+it.Name)
			models := fmt.Sprintf("%s/%s", it.Config.Models.Orchestrator, it.Config.Models.Executor)
			maxModelW := maxInt(4, innerW-lipgloss.Width(left)-2)
			right := StyleOnBG(ColorMuted, rowBG, false).Render(Truncate(models, maxModelW))
			lines = append(lines, alignOnBG(left, right, innerW, rowBG))
		}
	}

	content := strings.Join(lines, "\n")
	return theme.SidebarLast.Width(maxInt(12, width-1)).Height(innerH).Render(content)
}

// SelectAtVisibleRow selects the item displayed at 0-based rowOffset inside the pane (after top padding + title).
func (p *DemandListPane) SelectAtVisibleRow(rowOffset, paneHeight int) bool {
	if len(p.Runs) == 0 || rowOffset < 0 {
		return false
	}
	availRows := maxInt(1, paneHeight-3)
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
