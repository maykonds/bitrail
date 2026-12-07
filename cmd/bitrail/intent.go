package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"bitrail/internal/agents"
	"bitrail/internal/config"
	"bitrail/internal/preflight"
	"bitrail/internal/skills"
	"bitrail/internal/store"
	"bitrail/templates"
)

// runIntent executes the experimental Stage-1 Intent Compiler skill in strict read-only mode,
// completely independent of the FSM (`bitrail run`). It produces a Markdown Engineering Brief
// and never modifies repositories or starts execution.
func runIntent(args []string) error {
	fs := flag.NewFlagSet("intent", flag.ContinueOnError)
	homeFlag := fs.String("home", "", "override BitRail home directory (default ~/.bitrail)")
	agentFlag := fs.String("agent", "", "override active_agent from config.yaml")
	effortFlag := fs.String("effort", "", "reasoning effort override (low|medium|high|xhigh|max)")
	outFlag := fs.String("out", "", "optional path to write the compiled Engineering Brief (atomic)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	request := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if request == "" {
		return fmt.Errorf("request is required, e.g. bitrail intent \"A aplicação está lenta, implemente Redis.\"")
	}

	homeDir, err := resolveHome(*homeFlag)
	if err != nil {
		return err
	}
	cfg, err := config.LoadConfig(filepath.Join(homeDir, "config.yaml"))
	if err != nil {
		return fmt.Errorf("load config (run 'bitrail init' first): %w", err)
	}

	agentName := strings.TrimSpace(*agentFlag)
	if agentName == "" {
		agentName = cfg.ActiveAgent
	}
	agCfg, ok := cfg.Agents[agentName]
	if !ok {
		return fmt.Errorf("agent %q not found in config.yaml", agentName)
	}
	runner, err := agents.NewRunner(agentName, agCfg)
	if err != nil {
		return err
	}

	skillMD, err := loadIntentCompilerSkill(filepath.Join(homeDir, "skills"))
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Optional deterministic preflight when @project mentions exist in projects.yaml (0 tokens).
	var contextMD string
	var workDir string
	var addDirs []string
	if mentions := preflight.ParseProjectMentions(request); len(mentions) > 0 {
		if pf, pfErr := config.LoadProjects(filepath.Join(homeDir, "projects.yaml")); pfErr == nil {
			if pfRes, rErr := preflight.Run(ctx, preflight.Request{
				RunID:        "intent-preview",
				Prompt:       request,
				ProjectsFile: pf,
				SkillsDir:    filepath.Join(homeDir, "skills"),
			}); rErr == nil {
				contextMD = pfRes.ContextMarkdown
				for _, id := range pfRes.Projects {
					if p, ok := pf.Projects[id]; ok {
						if exp, eErr := config.ExpandPath(p.Path); eErr == nil {
							if workDir == "" {
								workDir = exp
							}
							addDirs = append(addDirs, exp)
						}
					}
				}
			}
		}
	}

	prompt := buildIntentCompilerPrompt(skillMD, request, contextMD)
	evCh, resCh := runner.Run(ctx, agents.Request{
		Prompt:    prompt,
		Role:      agents.RoleOrchestrator,
		Mode:      agents.ModeReadOnly,
		Effort:    strings.TrimSpace(*effortFlag),
		Ephemeral: true,
		WorkDir:   workDir,
		AddDirs:   addDirs,
	})
	for range evCh {
	}
	res := <-resCh
	if res.Err != nil {
		return fmt.Errorf("intent compiler (%s): %w", agentName, res.Err)
	}

	brief := strings.TrimSpace(res.Output) + "\n"
	if outPath := strings.TrimSpace(*outFlag); outPath != "" {
		if err := store.WriteFileAtomic(outPath, []byte(brief), 0o644); err != nil {
			return fmt.Errorf("write brief %s: %w", outPath, err)
		}
		fmt.Fprintf(os.Stderr, "Brief salvo em: %s\n", outPath)
	}
	fmt.Print(brief)

	u := store.PhaseUsage{
		InputTokens:              res.Usage.InputTokens,
		OutputTokens:             res.Usage.OutputTokens,
		CacheReadInputTokens:     res.Usage.CacheReadInputTokens,
		CacheCreationInputTokens: res.Usage.CacheCreationInputTokens,
		CostUSD:                  res.Usage.CostUSD,
		NumTurns:                 res.Usage.NumTurns,
		Calls:                    res.Usage.Calls,
	}
	fmt.Fprintf(os.Stderr, "\n[bitrail intent] provider=%s model=%s fresh=%d cache_read=%d cost=$%.4f duration=%s [%s]\n",
		agentName, res.Model, u.FreshTokens(), u.CacheReadInputTokens, u.CostUSD, res.Duration.Round(10*1e6), res.TelemetryStatus)
	return nil
}

func loadIntentCompilerSkill(skillsDir string) (string, error) {
	composer := skills.New(skillsDir)
	if composed, err := composer.ComposeExplicit("intent/intent-compiler.md"); err == nil && len(composed.Entries) > 0 {
		return composed.Render(), nil
	}
	raw, err := templates.FS.ReadFile("skills/intent/intent-compiler.md")
	if err != nil {
		return "", fmt.Errorf("load embedded intent-compiler skill: %w", err)
	}
	return string(raw), nil
}

func buildIntentCompilerPrompt(skillMD, request, contextMD string) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(skillMD))
	b.WriteString("\n\n---\n\n# ORIGINAL USER REQUEST\n\n")
	b.WriteString(strings.TrimSpace(request))
	b.WriteByte('\n')
	if strings.TrimSpace(contextMD) != "" {
		b.WriteString("\n---\n\n# OPTIONAL REPOSITORY CONTEXT (01-context.md)\n\n")
		b.WriteString(strings.TrimSpace(contextMD))
		b.WriteByte('\n')
	}
	b.WriteString("\n---\n\nProduce ONLY the proportional Markdown Engineering Brief following the Intent Compiler protocol above. Do NOT modify any files or execute implementation steps.\n")
	return b.String()
}
