package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bitrail/internal/config"
)

func TestInitHomeInstallsIntentCompilerSkillAndFallbackWorks(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, false); err != nil {
		t.Fatalf("InitHome: %v", err)
	}
	skillPath := filepath.Join(home, "skills", "intent", "intent-compiler.md")
	if _, err := os.Stat(skillPath); err != nil {
		t.Fatalf("expected InitHome to install %s: %v", skillPath, err)
	}

	// Loads from installed skills dir.
	md, err := loadIntentCompilerSkill(filepath.Join(home, "skills"))
	if err != nil || !strings.Contains(md, "Intent Compiler") {
		t.Fatalf("loadIntentCompilerSkill from disk failed: err=%v", err)
	}

	// Falls back to embedded template when skills dir is empty.
	fb, err := loadIntentCompilerSkill(t.TempDir())
	if err != nil || !strings.Contains(fb, "Intent Compiler") {
		t.Fatalf("loadIntentCompilerSkill embedded fallback failed: err=%v", err)
	}

	prompt := buildIntentCompilerPrompt(fb, "Corrija o texto do botão.", "")
	if !strings.Contains(prompt, "Corrija o texto do botão.") || !strings.Contains(prompt, "Do NOT modify any files") {
		t.Fatalf("unexpected intent compiler prompt:\n%s", prompt)
	}
}
