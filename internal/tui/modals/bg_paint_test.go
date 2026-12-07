package modals

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"bitrail/internal/tui/panes"
)

// visibleWithoutBG counts lines where a printable cell has no background set.
func visibleWithoutBG(s string) int {
	n, hasBG := 0, false
	for _, line := range strings.Split(s, "\n") {
		gap := false
		for i := 0; i < len(line); {
			if line[i] == 0x1b && i+1 < len(line) && line[i+1] == '[' {
				k := i + 2
				for k < len(line) && (line[k] < 0x40 || line[k] > 0x7e) {
					k++
				}
				if k < len(line) && line[k] == 'm' {
					ps := strings.Split(line[i+2:k], ";")
					for j := 0; j < len(ps); j++ {
						switch p := ps[j]; {
						case p == "" || p == "0" || p == "49":
							hasBG = false
						case p == "38" || p == "48":
							hasBG = hasBG || p == "48"
							if j+1 < len(ps) && ps[j+1] == "5" {
								j += 2
							} else if j+1 < len(ps) && ps[j+1] == "2" {
								j += 4
							}
						}
					}
				}
				i = k + 1
				continue
			}
			gap = gap || !hasBG
			i++
		}
		if gap {
			n++
		}
	}
	return n
}

func TestModalsHaveNoBackgroundGaps(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
	theme := panes.DefaultTheme()

	p := NewCommandPalette()
	p.SetWidth(120)
	p.Show()
	if n := visibleWithoutBG(p.View(theme)); n != 0 {
		t.Errorf("command palette: %d line(s) show the terminal background", n)
	}
	p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if n := visibleWithoutBG(p.View(theme)); n != 0 {
		t.Errorf("filtered command palette: %d line(s) show the terminal background", n)
	}

	r := NewResumeModal()
	r.SetWidth(120)
	r.ShowRetry("run", "ESCALATED", []string{"✗ @pos fora do escopo: a.dart"})
	if n := visibleWithoutBG(r.View(theme)); n != 0 {
		t.Errorf("resume modal: %d line(s) show the terminal background", n)
	}
}
