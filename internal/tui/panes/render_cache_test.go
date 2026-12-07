package panes

import (
	"strings"
	"testing"

	"bitrail/internal/contracts"
)

// Regression: View used a different viewport width formula than SetSize, so content was
// wrapped at one width and displayed at another.
func TestViewportWrapWidthMatchesDisplayedWidth(t *testing.T) {
	for _, w := range []int{20, 21, 22, 23, 24, 60, 101} {
		p := NewRightPane()
		p.SetSize(w, 30)
		p.SetTab(TabLogs)
		p.AppendLog(strings.Repeat("palavra ", 40))
		_ = p.View(DefaultTheme(), w, 30, true)
		if p.lastWrapWidth != p.Viewport.Width || p.Viewport.Width != viewportContentWidth(w) {
			t.Fatalf("width %d: wrapped at %d, displayed at %d (want %d)", w, p.lastWrapWidth, p.Viewport.Width, viewportContentWidth(w))
		}
	}
}

func TestQuestionsFormCacheRefreshesAfterTabSwitch(t *testing.T) {
	p := NewRightPane()
	p.SetSize(90, 30)
	p.InitQuestionsForm(&contracts.QuestionsReport{Questions: []contracts.Question{{
		ID: "Q1", Question: "QUAL_ESTRATEGIA_DE_RETRY?", Type: "single_choice", Options: []string{"a", "b"}, Default: "a",
	}}})
	p.SetTab(TabQuestions)
	if !strings.Contains(p.View(DefaultTheme(), 90, 30, true), "QUAL_ESTRATEGIA_DE_RETRY?") {
		t.Fatal("questions form not rendered")
	}
	p.SetTab(TabLogs)
	_ = p.View(DefaultTheme(), 90, 30, true)
	p.SetTab(TabQuestions)
	if !strings.Contains(p.View(DefaultTheme(), 90, 30, true), "QUAL_ESTRATEGIA_DE_RETRY?") {
		t.Fatal("cached questions form must be restored after the viewport showed another tab")
	}
}

func TestTabSegmentsCachedPerFrameInputs(t *testing.T) {
	p := NewRightPane()
	p.SetSize(100, 30)
	a := p.tabSegments(true)
	b := p.tabSegments(true)
	if &a[0] != &b[0] {
		t.Fatal("identical inputs must reuse the cached tab segments")
	}
	p.SpecApprovalActive = true
	c := p.tabSegments(true)
	if &a[0] == &c[0] || !strings.Contains(strings.Join(c, ""), "●") {
		t.Fatal("an alert change must re-render the tabs")
	}
}
