package panes

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"bitrail/internal/contracts"
	"bitrail/internal/store"
)

// forceTrueColor renders with real SGR sequences (tests have no TTY → Ascii profile).
func forceTrueColor(t *testing.T) {
	t.Helper()
	t.Setenv("CLICOLOR_FORCE", "1")
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
}

// bgGaps returns the visible lines containing cells printed without any background, i.e.
// where the terminal's own background would show through.
func bgGaps(s string) []string {
	var gaps []string
	hasBG := false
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
						case p == "38" || p == "48" || p == "58":
							if p == "48" {
								hasBG = true
							}
							if j+1 < len(ps) && ps[j+1] == "5" {
								j += 2
							} else if j+1 < len(ps) && ps[j+1] == "2" {
								j += 4
							}
						case len(p) == 2 && p[0] == '4' && p[1] <= '7', len(p) == 3 && strings.HasPrefix(p, "10"):
							hasBG = true
						}
					}
				}
				i = k + 1
				continue
			}
			if !hasBG {
				gap = true
			}
			i++
		}
		if gap {
			gaps = append(gaps, line)
		}
	}
	return gaps
}

func TestPaintBGKeepsBackgroundAfterResets(t *testing.T) {
	forceTrueColor(t)
	inner := lipgloss.NewStyle().Foreground(ColorAccent).Render("A") + " mid " +
		lipgloss.NewStyle().Foreground(ColorErr).Render("B") + " tail\nsecond " +
		lipgloss.NewStyle().Background(ColorErrSoft).Render("own-bg") + " end"
	if len(bgGaps(inner)) == 0 {
		t.Fatal("fixture must reproduce the gap")
	}
	if g := bgGaps(PaintBG(inner, ColorSurface)); len(g) != 0 {
		t.Fatalf("gaps after PaintBG: %q", g)
	}
	// An inner segment's explicit background survives (48;… is not a reset).
	if !strings.Contains(PaintBG(inner, ColorSurface), bgSequence(ColorErrSoft)) {
		t.Fatal("inner explicit background lost")
	}
}

func TestSGRResetsBackground(t *testing.T) {
	cases := map[string]bool{
		"": true, "0": true, "49": true, "1;0": true,
		"38;5;0": false, "38;2;0;0;0": false, "1": false, "48;5;0": false,
		"0;48;2;1;2;3": false, "41": false, "0;38;5;252": true, "103": false,
	}
	for p, want := range cases {
		if got := sgrResetsBackground(p); got != want {
			t.Errorf("sgrResetsBackground(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestSpecTabHasNoBackgroundGaps(t *testing.T) {
	forceTrueColor(t)
	rp := NewRightPane()
	rp.Artifacts = RunArtifacts{
		Meta: &store.RunMeta{RunID: "r", State: store.StateSpec},
		Spec: &contracts.Spec{Title: "Combos", CommitType: "feat", BranchSlug: "combos", ExecutionOrder: []string{"pos"}},
		SpecMD: "# Spec\n\nTexto com **negrito**, `code` e [link](http://x).\n\n## Itens\n\n- um *dois* tres\n- `quatro`\n\n" +
			"```go\nfunc x() {}\n```\n\n> citação\n",
	}
	rp.SetSize(90, 40)
	rp.SetTab(TabSpec)
	view := rp.View(DefaultTheme(), 90, 40, true)
	if !strings.Contains(view, "negrito") {
		t.Fatalf("spec not rendered:\n%s", view)
	}
	if g := bgGaps(view); len(g) != 0 {
		t.Fatalf("%d line(s) show the terminal background, first: %q", len(g), g[0])
	}
}
