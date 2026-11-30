package panes

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// naiveLogs reproduces the former full re-render of the live logs (reference output).
func naiveLogs(p *RightPane, wrapW int) string {
	wrapped := WrapText(strings.Join(p.LiveLogs(), "\n"), wrapW)
	lines := strings.Split(wrapped, "\n")
	for i, ln := range lines {
		lines[i] = p.Theme.FormatLogLine(ln)
	}
	return strings.Join(lines, "\n")
}

func logsBody(p *RightPane, wrapW int) string {
	out := p.renderLogsContent(wrapW)
	parts := strings.SplitN(out, "\n", 3) // header, hairline, body
	return parts[2]
}

func TestLogCacheMatchesFullRenderAcrossAppendsAndResize(t *testing.T) {
	p := NewRightPane()
	p.ResetLiveLogs("")
	p.SetTab(TabLogs)
	for i := 0; i < 500; i++ {
		switch {
		case i%41 == 0:
			p.AppendLog(fmt.Sprintf("[10:00:%02d] STATE A -> B linha %d [stderr] %s", i%60, i, strings.Repeat("z", i%90)))
		case i%17 == 0:
			p.AppendStreamText("[10:00:00] [spec] ", "quebra\nnova ")
		default:
			p.AppendStreamText("[10:00:00] [spec] ", fmt.Sprintf("token%d ", i))
		}
		if i%100 == 0 {
			if got, want := logsBody(p, 40), naiveLogs(p, 40); got != want {
				t.Fatalf("cached render diverged at step %d", i)
			}
		}
	}
	for _, w := range []int{40, 23, 77, 40} {
		if got, want := logsBody(p, w), naiveLogs(p, w); got != want {
			t.Fatalf("render after resize to %d differs from a full re-wrap", w)
		}
		for _, ln := range strings.Split(WrapText(strings.Join(p.LiveLogs(), "\n"), w), "\n") {
			if len([]rune(ln)) > w {
				t.Fatalf("line wider than %d after resize: %q", w, ln)
			}
		}
	}
}

func TestLiveLogsRingBufferAndStreamLineCap(t *testing.T) {
	p := NewRightPane()
	for i := 0; i < maxLiveLogs+500; i++ {
		p.AppendLog(fmt.Sprintf("line %d", i))
	}
	if len(p.LiveLogs()) != maxLiveLogs || p.LiveLogs()[0] != "line 500" {
		t.Fatalf("ring buffer kept %d entries, first=%q", len(p.LiveLogs()), p.LiveLogs()[0])
	}
	if cap(p.LiveLogs()) > 2*maxLiveLogs+64 {
		t.Fatalf("backing array grew unbounded: cap=%d", cap(p.LiveLogs()))
	}

	p.ResetLiveLogs("")
	for i := 0; i < 5000; i++ {
		p.AppendStreamText("[p] ", "abcdefghij")
	}
	for _, ln := range p.LiveLogs() {
		if len(ln) > maxStreamLineBytes {
			t.Fatalf("open stream line exceeded cap: %d bytes", len(ln))
		}
	}
	if got := strings.Count(strings.Join(p.LiveLogs(), ""), "abcdefghij"); got != 5000 {
		t.Fatalf("stream text lost while splitting long lines: %d/5000", got)
	}
}

func appendTokens(b *testing.B, n int) time.Duration {
	p := NewRightPane()
	p.SetSize(100, 40)
	p.SetTab(TabLogs)
	p.ResetLiveLogs("")
	start := time.Now()
	for i := 0; i < n; i++ {
		p.AppendStreamText("[10:00:00] [execute/@api] ", fmt.Sprintf("tok%d ", i))
		if i%50 == 0 {
			p.AppendLog("[10:00:00] ⚙ read_file")
		}
	}
	return time.Since(start)
}

// BenchmarkAppendStreamText reports per-append cost at 1k and 10k tokens; with the incremental
// cache the per-append cost stays roughly constant instead of growing with the log size.
func BenchmarkAppendStreamText(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		b.Run(fmt.Sprintf("tokens=%d", n), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				d := appendTokens(b, n)
				b.ReportMetric(float64(d.Nanoseconds())/float64(n), "ns/append")
			}
		})
	}
}
