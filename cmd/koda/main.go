package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"koda/internal/config"
	"koda/internal/preflight"
	"koda/internal/store"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "koda: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		printUsage()
		return nil
	}

	switch args[0] {
	case "init":
		return runInit(args[1:])
	case "preflight":
		return runPreflight(args[1:])
	case "-h", "--help", "help":
		printUsage()
		return nil
	default:
		return fmt.Errorf("unknown subcommand %q (available in M1: init, preflight)", args[0])
	}
}

func printUsage() {
	fmt.Println(`KODA — Knowledge-Oriented Dev Agent (M1 Foundation)

Usage:
  koda init [--force] [--home <dir>]
      Initialize ~/.koda with default config.yaml, projects.yaml, PR template, and skills.

  koda preflight [--home <dir>] "<prompt with @project>"
      Run deterministic pre-flight (0 tokens) and write 01-context.md into ~/.koda/runs/<run_id>/.`)
}

func resolveHome(flagHome string) (string, error) {
	if strings.TrimSpace(flagHome) != "" {
		return config.ExpandPath(flagHome)
	}
	return config.HomeDir()
}

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	force := fs.Bool("force", false, "overwrite existing files in KODA home")
	homeFlag := fs.String("home", "", "override KODA home directory (default ~/.koda)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	homeDir, err := resolveHome(*homeFlag)
	if err != nil {
		return err
	}

	res, err := config.InitHome(homeDir, *force)
	if err != nil {
		return err
	}

	fmt.Printf("KODA workspace initialized at %s\n", res.HomeDir)
	fmt.Printf("  created: %d file(s)\n", len(res.Created))
	fmt.Printf("  skipped: %d file(s)\n", len(res.Skipped))
	return nil
}

func runPreflight(args []string) error {
	fs := flag.NewFlagSet("preflight", flag.ContinueOnError)
	homeFlag := fs.String("home", "", "override KODA home directory (default ~/.koda)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	prompt := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if prompt == "" {
		return fmt.Errorf("prompt is required, e.g. koda preflight \"@projeto ajustar webhook\"")
	}

	homeDir, err := resolveHome(*homeFlag)
	if err != nil {
		return err
	}

	cfg, err := config.LoadConfig(filepath.Join(homeDir, "config.yaml"))
	if err != nil {
		return fmt.Errorf("load config (run 'koda init' first): %w", err)
	}
	pf, err := config.LoadProjects(filepath.Join(homeDir, "projects.yaml"))
	if err != nil {
		return fmt.Errorf("load projects: %w", err)
	}

	mentions := preflight.ParseProjectMentions(prompt)
	if len(mentions) == 0 {
		return fmt.Errorf("no @project mentioned in prompt")
	}

	activeAgent := cfg.Agents[cfg.ActiveAgent]
	st := store.New(homeDir)
	meta, err := st.CreateRun(
		prompt,
		mentions,
		cfg.ActiveAgent,
		activeAgent.Models.Orchestrator,
		activeAgent.Models.Executor,
	)
	if err != nil {
		return fmt.Errorf("create run: %w", err)
	}

	res, err := preflight.Run(context.Background(), preflight.Request{
		RunID:        meta.RunID,
		Timestamp:    meta.CreatedAt,
		Prompt:       prompt,
		ProjectsFile: pf,
		SkillsDir:    filepath.Join(homeDir, "skills"),
	})
	if err != nil {
		meta.State = store.StateError
		_ = st.SaveMeta(meta)
		return err
	}

	if err := st.WriteArtifact(meta.RunID, "01-context.md", []byte(res.ContextMarkdown)); err != nil {
		return fmt.Errorf("write 01-context.md: %w", err)
	}

	contextPath := filepath.Join(st.RunDir(meta.RunID), "01-context.md")
	fmt.Printf("Run ID:   %s\n", meta.RunID)
	fmt.Printf("Projects: %s\n", strings.Join(res.Projects, ", "))
	fmt.Printf("Context:  %s\n", contextPath)
	fmt.Printf("Elapsed:  %d ms\n", res.Duration.Milliseconds())
	if res.Duration > 500*time.Millisecond {
		fmt.Fprintf(os.Stderr, "warning: preflight took %s (> 500ms budget)\n", res.Duration)
	}
	return nil
}
