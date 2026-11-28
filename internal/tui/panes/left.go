package panes

import (
	"fmt"
	"sort"
	"strings"

	"koda/internal/config"
	"koda/internal/store"
)

// LeftPaneID identifies one of the three stacked panes in the left column (30%).
type LeftPaneID int

const (
	PaneDemands LeftPaneID = iota
	PaneProjects
	PaneAgents
)

// DemandListPane renders [1] Demandas.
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

// View renders the [1] Demandas pane box.
func (p *DemandListPane) View(theme Theme, width, height int, focused bool, activeRunID string) string {
	innerW := maxInt(10, width-4)
	innerH := maxInt(1, height-2)

	titleStyle := theme.PaneTitle
	boxStyle := theme.PaneInactive
	if focused {
		titleStyle = theme.PaneTitleFocus
		boxStyle = theme.PaneActive
	}

	var lines []string
	lines = append(lines, titleStyle.Render(fmt.Sprintf("[1] Demandas (%d)", len(p.Runs))))

	maxItems := maxInt(1, innerH-1)
	if len(p.Runs) == 0 {
		lines = append(lines, theme.ItemMuted.Render("Nenhuma demanda. Pressione [n]."))
	} else {
		start := visibleStart(p.Selected, len(p.Runs), maxItems)
		end := minInt(len(p.Runs), start+maxItems)
		for i := start; i < end; i++ {
			r := p.Runs[i]
			prefix := " "
			if r.RunID == activeRunID {
				prefix = "▶"
			}
			line := fmt.Sprintf("%s %s %s", prefix, shortStateGlyph(r.State), Truncate(r.RunID, innerW-4))
			if i == p.Selected {
				lines = append(lines, theme.ItemSelected.Width(innerW).Render(Truncate(line, innerW)))
			} else {
				lines = append(lines, theme.ItemNormal.Render(Truncate(line, innerW)))
			}
		}
	}

	content := strings.Join(lines, "\n")
	return boxStyle.Width(maxInt(12, width-2)).Height(innerH).Render(content)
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

// View renders the [2] Projetos (@) pane box.
func (p *ProjectListPane) View(theme Theme, width, height int, focused bool) string {
	innerW := maxInt(10, width-4)
	innerH := maxInt(1, height-2)

	titleStyle := theme.PaneTitle
	boxStyle := theme.PaneInactive
	if focused {
		titleStyle = theme.PaneTitleFocus
		boxStyle = theme.PaneActive
	}

	var lines []string
	lines = append(lines, titleStyle.Render(fmt.Sprintf("[2] Projetos (@) (%d)", len(p.Items))))

	maxItems := maxInt(1, innerH-1)
	if len(p.Items) == 0 {
		lines = append(lines, theme.ItemMuted.Render("Nenhum projeto em projects.yaml"))
	} else {
		start := visibleStart(p.Selected, len(p.Items), maxItems)
		end := minInt(len(p.Items), start+maxItems)
		for i := start; i < end; i++ {
			it := p.Items[i]
			stack := it.Config.Stack
			if stack == "" {
				stack = "-"
			}
			line := fmt.Sprintf("@%s (%s)", it.ID, stack)
			if i == p.Selected {
				lines = append(lines, theme.ItemSelected.Width(innerW).Render(Truncate(line, innerW)))
			} else {
				lines = append(lines, theme.ItemNormal.Render(Truncate(line, innerW)))
			}
		}
	}

	content := strings.Join(lines, "\n")
	return boxStyle.Width(maxInt(12, width-2)).Height(innerH).Render(content)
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

// View renders the [3] Agentes & Modelos pane box.
func (p *AgentListPane) View(theme Theme, width, height int, focused bool) string {
	innerW := maxInt(10, width-4)
	innerH := maxInt(1, height-2)

	titleStyle := theme.PaneTitle
	boxStyle := theme.PaneInactive
	if focused {
		titleStyle = theme.PaneTitleFocus
		boxStyle = theme.PaneActive
	}

	var lines []string
	lines = append(lines, titleStyle.Render("[3] Agentes & Modelos"))

	maxItems := maxInt(1, innerH-1)
	if len(p.Items) == 0 {
		lines = append(lines, theme.ItemMuted.Render("Nenhum agente configurado"))
	} else {
		start := visibleStart(p.Selected, len(p.Items), maxItems)
		end := minInt(len(p.Items), start+maxItems)
		for i := start; i < end; i++ {
			it := p.Items[i]
			mark := " "
			if it.Name == p.ActiveAgent {
				mark = "★"
			}
			line := fmt.Sprintf("%s %s (%s/%s)", mark, it.Name, it.Config.Models.Orchestrator, it.Config.Models.Executor)
			if i == p.Selected {
				lines = append(lines, theme.ItemSelected.Width(innerW).Render(Truncate(line, innerW)))
			} else if !it.Config.Enabled {
				lines = append(lines, theme.ItemMuted.Render(Truncate(line, innerW)))
			} else {
				lines = append(lines, theme.ItemNormal.Render(Truncate(line, innerW)))
			}
		}
	}

	content := strings.Join(lines, "\n")
	return boxStyle.Width(maxInt(12, width-2)).Height(innerH).Render(content)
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
