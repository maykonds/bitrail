package session

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var uuidRe = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// PreLaunchSnapshot captures on-disk native CLI transcript mtimes before spawning a session.
// Ported from BitRail v2.2 cli/telemetry.py for zero-token native_session_id discovery (RF-05).
type PreLaunchSnapshot struct {
	Agent        string
	WorkDir      string
	LaunchedAt   time.Time
	AssignedSID  string
	BeforeMtimes map[string]time.Time
}

// CapturePreLaunchSnapshot records existing native transcript files for claude, agy, or codex.
func CapturePreLaunchSnapshot(agent, workDir, assignedSID string) *PreLaunchSnapshot {
	snap := &PreLaunchSnapshot{
		Agent:        strings.ToLower(strings.TrimSpace(agent)),
		WorkDir:      workDir,
		LaunchedAt:   time.Now(),
		AssignedSID:  assignedSID,
		BeforeMtimes: make(map[string]time.Time),
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return snap
	}

	switch snap.Agent {
	case "claude":
		matches, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", "*.jsonl"))
		for _, f := range matches {
			if st, err := os.Stat(f); err == nil {
				snap.BeforeMtimes[f] = st.ModTime()
			}
		}
	case "agy":
		brain := filepath.Join(home, ".gemini", "antigravity-cli", "brain")
		entries, _ := os.ReadDir(brain)
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			tf := filepath.Join(brain, e.Name(), ".system_generated", "logs", "transcript.jsonl")
			if st, err := os.Stat(tf); err == nil {
				snap.BeforeMtimes[e.Name()] = st.ModTime()
			}
		}
	case "codex":
		base := os.Getenv("CODEX_HOME")
		if base == "" {
			base = filepath.Join(home, ".codex")
		}
		_ = filepath.WalkDir(filepath.Join(base, "sessions"), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if strings.HasPrefix(d.Name(), "rollout-") && strings.HasSuffix(d.Name(), ".jsonl") {
				if info, serr := d.Info(); serr == nil {
					snap.BeforeMtimes[p] = info.ModTime()
				}
			}
			return nil
		})
	}
	return snap
}

// DiscoverNativeSessionID inspects native CLI transcript files created/updated since snap.LaunchedAt.
func DiscoverNativeSessionID(snap *PreLaunchSnapshot) string {
	if snap == nil {
		return ""
	}
	if snap.AssignedSID != "" {
		return snap.AssignedSID
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}

	type cand struct {
		id string
		mt time.Time
	}
	var candidates []cand
	cutoff := snap.LaunchedAt.Add(-2 * time.Second)

	switch snap.Agent {
	case "claude":
		matches, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", "*.jsonl"))
		for _, f := range matches {
			st, err := os.Stat(f)
			if err != nil || st.ModTime().Before(cutoff) {
				continue
			}
			if prev, ok := snap.BeforeMtimes[f]; !ok || st.ModTime().After(prev) {
				sid := strings.TrimSuffix(filepath.Base(f), ".jsonl")
				candidates = append(candidates, cand{id: sid, mt: st.ModTime()})
			}
		}
	case "agy":
		brain := filepath.Join(home, ".gemini", "antigravity-cli", "brain")
		entries, _ := os.ReadDir(brain)
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			tf := filepath.Join(brain, e.Name(), ".system_generated", "logs", "transcript.jsonl")
			st, err := os.Stat(tf)
			if err != nil || st.ModTime().Before(cutoff) {
				continue
			}
			if prev, ok := snap.BeforeMtimes[e.Name()]; !ok || st.ModTime().After(prev) {
				candidates = append(candidates, cand{id: e.Name(), mt: st.ModTime()})
			}
		}
	case "codex":
		base := os.Getenv("CODEX_HOME")
		if base == "" {
			base = filepath.Join(home, ".codex")
		}
		_ = filepath.WalkDir(filepath.Join(base, "sessions"), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if strings.HasPrefix(d.Name(), "rollout-") && strings.HasSuffix(d.Name(), ".jsonl") {
				if info, serr := d.Info(); serr == nil && !info.ModTime().Before(cutoff) {
					if prev, ok := snap.BeforeMtimes[p]; !ok || info.ModTime().After(prev) {
						if sid := uuidRe.FindString(d.Name()); sid != "" {
							candidates = append(candidates, cand{id: sid, mt: info.ModTime()})
						}
					}
				}
			}
			return nil
		})
	}

	if len(candidates) == 0 {
		return ""
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].mt.After(candidates[j].mt) })
	return candidates[0].id
}
