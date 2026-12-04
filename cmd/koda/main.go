package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"koda/internal/agents"
	"koda/internal/config"
	"koda/internal/contracts"
	"koda/internal/orchestrator"
	"koda/internal/preflight"
	"koda/internal/store"
	"koda/internal/tui"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "koda: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return runTUI(nil)
	}

	switch args[0] {
	case "tui":
		return runTUI(args[1:])
	case "init":
		return runInit(args[1:])
	case "preflight":
		return runPreflight(args[1:])
	case "run":
		return runHeadless(args[1:])
	case "resume":
		return runResume(args[1:])
	case "followup":
		return runFollowup(args[1:])
	case "map":
		return runMapArea(args[1:])
	case "init-repo":
		return runInitRepo(args[1:])
	case "stats":
		return runStats(args[1:])
	case "bench":
		return runBench(args[1:])
	case "intent":
		return runIntent(args[1:])
	case "-h", "--help", "help":
		printUsage()
		return nil
	default:
		if strings.HasPrefix(args[0], "-") {
			return runTUI(args)
		}
		return fmt.Errorf("unknown subcommand %q (available: tui, init, preflight, run, resume, followup, map, init-repo, stats, bench, intent)", args[0])
	}
}

func printUsage() {
	fmt.Println(`KODA — Knowledge-Oriented Dev Agent

Usage:
  koda [--home <dir>]
  koda tui [--home <dir>]
      Launch the interactive Bubble Tea TUI (lazygit/lazydocker style).

  koda init [--force] [--home <dir>]
      Initialize ~/.koda with default config.yaml, projects.yaml, PR template, and skills.

  koda preflight [--home <dir>] "<prompt with @project>"
      Run deterministic pre-flight (0 tokens) and write 01-context.md into ~/.koda/runs/<run_id>/.

  koda run [--home <dir>] [--agent <name>] [--profile inspect|fast|standard|strict] [--intent-mode direct|compile|deep] [--auto-approve] [--strategy <strategy>] "<prompt with @project>"
      Run the full headless FSM (Phases 1-8): Pre-flight -> Discovery -> Spec -> Execute -> Dual Gate -> Consolidate -> Delivery.

  koda resume [--home <dir>] [--agent <name>] [--auto-approve] [--strategy <strategy>] [--instructions <text>] <run_id>
      Resume an interrupted, failed, cancelled, or escalated run from its last saved artifacts and worktree.

  koda followup [--home <dir>] [--agent <name>] [--profile fast|standard|strict] [--attach <file>]... [--auto-approve] [--strategy <strategy>] <run_id> "<o que falhou / o que ajustar>"
      Post-delivery adjustment of a DONE run: triages only the reported items against the delivered code,
      executes them on the same branch (the open PR updates) or on a new branch if it was already merged.

  koda map [--home <dir>] [--agent <name>] [--paths <glob>]... [--hint <text>] [--force] @<project> <area>
      Document one area of a (legacy) repository into .koda/areas/<area>.md (1 read-only call). Areas load
      automatically in future demands whose impact map touches their globs.

  koda init-repo [--home <dir>] [--agent <name>] [--force] <project>
      Analyze an existing registered project in read-only mode and generate AGENTS.md + .koda/ baseline.

  koda stats [--home <dir>] [run_id]
      Print offline telemetry summary (0 tokens) from usage-ledger.jsonl / meta.json, separating fresh vs cache tokens and grouping by provider.

  koda bench report [--home <dir>] [--json]
      Compute passive empirical benchmark metrics (0 tokens) over persisted runs, grouped by provider.

  koda intent [--home <dir>] [--agent <name>] [--effort <level>] [--out <file>] "<request>"
      Experimental read-only Intent Compiler (Stage 1): compiles an informal request into a Markdown Engineering Brief without modifying repos or starting a run.`)
}

func runTUI(args []string) error {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	homeFlag := fs.String("home", "", "override KODA home directory (default ~/.koda)")
	if err := fs.Parse(args); err != nil {
		return err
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

	return tui.Run(tui.Options{
		HomeDir:      homeDir,
		Config:       cfg,
		ProjectsFile: pf,
		Store:        store.New(homeDir),
	})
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
	upgrade := fs.Bool("upgrade", false, "refresh koda-owned skills (skills/phases, skills/intent) to this version, keeping <file>.bak of changed ones; config, projects and your own skills are untouched")
	homeFlag := fs.String("home", "", "override KODA home directory (default ~/.koda)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *force && *upgrade {
		return fmt.Errorf("--force and --upgrade are mutually exclusive")
	}

	homeDir, err := resolveHome(*homeFlag)
	if err != nil {
		return err
	}

	var res *config.InitResult
	if *upgrade {
		res, err = config.UpgradeHome(homeDir)
	} else {
		res, err = config.InitHome(homeDir, *force)
	}
	if err != nil {
		return err
	}

	fmt.Printf("KODA workspace initialized at %s\n", res.HomeDir)
	fmt.Printf("  created: %d file(s)\n", len(res.Created))
	fmt.Printf("  skipped: %d file(s)\n", len(res.Skipped))
	if *upgrade {
		fmt.Printf("  updated: %d skill(s)\n", len(res.Updated))
		for _, u := range res.Updated {
			fmt.Printf("    %s (previous: %s.bak)\n", u, u)
		}
	}
	return nil
}

func runPreflight(args []string) error {
	fs := flag.NewFlagSet("preflight", flag.ContinueOnError)
	homeFlag := fs.String("home", "", "override KODA home directory (default ~/.koda)")
	impact := fs.Bool("impact", false, "also compute the deterministic impact map and per-area memory, as a run does (0 tokens; exempt from the 500 ms budget)")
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

	var impactOpts *preflight.ImpactOptions
	if *impact {
		if impactOpts = preflight.ImpactOptionsFromConfig(cfg.Guardrails.Impact, homeDir); impactOpts == nil {
			fmt.Fprintln(os.Stderr, "warning: guardrails.impact.disabled is set; --impact ignored")
		}
	}
	res, err := preflight.Run(context.Background(), preflight.Request{
		RunID:        meta.RunID,
		Timestamp:    meta.CreatedAt,
		Prompt:       prompt,
		ProjectsFile: pf,
		SkillsDir:    filepath.Join(homeDir, "skills"),
		Impact:       impactOpts,
		MaxAreas:     cfg.Guardrails.Impact.MaxAreasPerRun,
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
	if res.Impact != nil {
		_ = st.WriteJSONArtifact(meta.RunID, "01-impact.json", res.Impact)
		if err := st.WriteArtifact(meta.RunID, "01-impact.md", []byte(res.Impact.Markdown())); err == nil {
			callers, co, areas := res.Impact.Counts()
			fmt.Printf("Impact:   %s (%d reference(s), %d co-change, %d area(s))\n", filepath.Join(st.RunDir(meta.RunID), "01-impact.md"), callers, co, areas)
		}
	}
	fmt.Printf("Elapsed:  %d ms\n", res.Duration.Milliseconds())
	if res.Duration > 500*time.Millisecond && impactOpts == nil {
		fmt.Fprintf(os.Stderr, "warning: preflight took %s (> 500ms budget)\n", res.Duration)
	}
	return nil
}

func runHeadless(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	homeFlag := fs.String("home", "", "override KODA home directory (default ~/.koda)")
	agentFlag := fs.String("agent", "", "override active_agent from config.yaml")
	profileFlag := fs.String("profile", "", "execution profile: inspect, fast, standard (default), or strict")
	intentModeFlag := fs.String("intent-mode", "", "intent preparation mode: direct (default, 0 tokens), compile, or deep")
	autoApprove := fs.Bool("auto-approve", false, "automatically accept defaults/approvals at human checkpoints")
	strategyFlag := fs.String("strategy", "", "delivery strategy override (commit_push_pr, commit_push, commit_only, discard)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	prompt := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if prompt == "" {
		return fmt.Errorf("prompt is required, e.g. koda run \"@projeto ajustar webhook\"")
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

	st := store.New(homeDir)
	engine, err := orchestrator.NewEngine(orchestrator.Dependencies{
		Config:       cfg,
		ProjectsFile: pf,
		Store:        st,
		HomeDir:      homeDir,
		SkillsDir:    filepath.Join(homeDir, "skills"),
		Runner:       runner,
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	profile, err := store.NormalizeProfile(*profileFlag)
	if err != nil {
		return err
	}
	intentMode, err := store.NormalizeIntentMode(*intentModeFlag)
	if err != nil {
		return err
	}

	sess, err := engine.Start(ctx, orchestrator.StartOptions{
		Prompt:        prompt,
		AgentOverride: agentName,
		Profile:       profile,
		IntentMode:    intentMode,
	})
	if err != nil {
		return err
	}

	fmt.Printf("KODA Run started: %s (agent=%s, profile=%s, intent=%s)\n", sess.RunID(), agentName, profile, intentMode)
	return driveHeadlessSession(sess, st, cfg, *autoApprove, *strategyFlag)
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func runFollowup(args []string) error {
	fs := flag.NewFlagSet("followup", flag.ContinueOnError)
	homeFlag := fs.String("home", "", "override KODA home directory (default ~/.koda)")
	agentFlag := fs.String("agent", "", "agent (default: the parent run's agent)")
	profileFlag := fs.String("profile", "", "fast | standard (default) | strict")
	autoApprove := fs.Bool("auto-approve", false, "automatically accept approvals at human checkpoints")
	strategyFlag := fs.String("strategy", "", "delivery strategy override (commit_push_pr, commit_push, commit_only, discard)")
	var attach multiFlag
	fs.Var(&attach, "attach", "log/stack trace file copied into 00-feedback.md (repeatable, max 5, last 64 KiB each)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) < 2 {
		return fmt.Errorf(`usage: koda followup <run_id> "<feedback>"`)
	}
	parentID := strings.TrimSpace(rest[0])
	feedback := strings.TrimSpace(strings.Join(rest[1:], " "))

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
	st := store.New(homeDir)

	agentName := strings.TrimSpace(*agentFlag)
	if agentName == "" {
		if parent, err := st.LoadMeta(parentID); err == nil {
			agentName = strings.TrimSpace(parent.Agent)
		}
	}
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
	engine, err := orchestrator.NewEngine(orchestrator.Dependencies{
		Config:       cfg,
		ProjectsFile: pf,
		Store:        st,
		HomeDir:      homeDir,
		SkillsDir:    filepath.Join(homeDir, "skills"),
		Runner:       runner,
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sess, err := engine.StartFollowup(ctx, orchestrator.StartFollowupOptions{
		ParentRunID:   parentID,
		Feedback:      feedback,
		Attachments:   attach,
		AgentOverride: agentName,
		Profile:       *profileFlag,
	})
	if err != nil {
		return err
	}
	fmt.Printf("KODA Follow-up started: %s (parent=%s, agent=%s)\n", sess.RunID(), parentID, agentName)
	return driveHeadlessSession(sess, st, cfg, *autoApprove, *strategyFlag)
}

func runMapArea(args []string) error {
	fs := flag.NewFlagSet("map", flag.ContinueOnError)
	homeFlag := fs.String("home", "", "override KODA home directory (default ~/.koda)")
	agentFlag := fs.String("agent", "", "override active_agent from config.yaml")
	hint := fs.String("hint", "", "what the area is, in your words (required without --paths)")
	force := fs.Bool("force", false, "rewrite an existing area (the current version is sent to preserve valid landmines)")
	var paths multiFlag
	fs.Var(&paths, "paths", "glob delimiting the area, relative to the project (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) != 2 {
		return fmt.Errorf("usage: koda map [--paths <glob>]... [--hint <text>] @<project> <area>")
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	res, err := orchestrator.MapArea(ctx, orchestrator.Dependencies{
		Config:       cfg,
		ProjectsFile: pf,
		HomeDir:      homeDir,
		SkillsDir:    filepath.Join(homeDir, "skills"),
		Runner:       runner,
	}, orchestrator.MapAreaOptions{ProjectID: rest[0], Area: rest[1], Paths: paths, Hint: *hint, Force: *force})
	if err != nil {
		return err
	}
	if res.Skipped {
		fmt.Printf("%s already exists in @%s (use --force to rewrite it)\n", res.File, res.ProjectID)
		return nil
	}
	fmt.Printf("Wrote %s in @%s (%d lines, paths: %s)\nReview and commit it with the project's code.\n", res.File, res.ProjectID, res.Lines, strings.Join(res.Paths, ", "))
	return nil
}

func runResume(args []string) error {
	fs := flag.NewFlagSet("resume", flag.ContinueOnError)
	homeFlag := fs.String("home", "", "override KODA home directory (default ~/.koda)")
	agentFlag := fs.String("agent", "", "override active_agent from config.yaml")
	autoApprove := fs.Bool("auto-approve", false, "automatically accept defaults/approvals at human checkpoints")
	strategyFlag := fs.String("strategy", "", "delivery strategy override (commit_push_pr, commit_push, commit_only, discard)")
	instrFlag := fs.String("instructions", "", "operator instructions injected into the resumed Executor prompts (saved in resume-notes.md)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	runID := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if runID == "" {
		return fmt.Errorf("run_id is required, e.g. koda resume 2026-11-30_01-my-demand")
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

	st := store.New(homeDir)
	engine, err := orchestrator.NewEngine(orchestrator.Dependencies{
		Config:       cfg,
		ProjectsFile: pf,
		Store:        st,
		HomeDir:      homeDir,
		SkillsDir:    filepath.Join(homeDir, "skills"),
		Runner:       runner,
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sess, err := engine.Resume(ctx, orchestrator.ResumeOptions{
		RunID:         runID,
		AgentOverride: agentName,
		Instructions:  *instrFlag,
	})
	if err != nil {
		return err
	}

	fmt.Printf("KODA Run resumed: %s (agent=%s)\n", sess.RunID(), agentName)
	return driveHeadlessSession(sess, st, cfg, *autoApprove, *strategyFlag)
}

func driveHeadlessSession(sess *orchestrator.RunSession, st *store.Store, cfg *config.Config, autoApprove bool, strategyFlag string) error {
	reader := bufio.NewReader(os.Stdin)

	for ev := range sess.Events() {
		switch ev.Type {
		case orchestrator.EventStateChanged:
			if ev.Message != "" {
				fmt.Printf("[%s] %s -> %s: %s\n", ev.RunID, ev.PrevState, ev.State, ev.Message)
			} else {
				fmt.Printf("[%s] %s -> %s\n", ev.RunID, ev.PrevState, ev.State)
			}
		case orchestrator.EventArtifactWritten:
			fmt.Printf("  artifact: %s\n", filepath.Join(st.RunDir(ev.RunID), ev.Artifact))
		case orchestrator.EventLog:
			fmt.Printf("  %s\n", ev.Message)
		case orchestrator.EventGate1Result:
			if ev.Gate1 != nil {
				fmt.Printf("  Gate 1 (pass %d): passed=%v checks=%d scope_violations=%d\n",
					ev.Gate1.Pass, ev.Gate1.Passed, len(ev.Gate1.ProjectChecks), len(ev.Gate1.ScopeViolations))
			}
		case orchestrator.EventReviewResult:
			if ev.Review != nil {
				fmt.Printf("  Blind Critic (pass %d): verdict=%s defects=%d\n",
					ev.Review.Pass, ev.Review.Verdict, len(ev.Review.Defects))
			}
		case orchestrator.EventAwaitingHuman:
			if err := handleHumanCheckpoint(sess, st, ev, reader, autoApprove, strategyFlag, cfg.Delivery.DefaultStrategy); err != nil {
				sess.Cancel()
				return err
			}
		case orchestrator.EventError:
			fmt.Fprintf(os.Stderr, "  error: %v\n", ev.Err)
		}
	}

	res := <-sess.Done()
	fmt.Printf("KODA Run finished: %s (state=%s)\n", res.RunID, res.FinalState)
	if res.Delivery != nil {
		for _, r := range res.Delivery.Repositories {
			fmt.Printf("  @%s: branch=%s commits=%d pushed=%v pr=%s\n",
				r.Project, r.Branch, len(r.Commits), r.Pushed, r.PRURL)
		}
	}
	if res.Err != nil {
		return res.Err
	}
	if res.FinalState == store.StateEscalated {
		return fmt.Errorf("run %s escalated after max_fix_passes; inspect worktrees for manual resolution", res.RunID)
	}
	return nil
}

func handleHumanCheckpoint(
	sess *orchestrator.RunSession,
	st *store.Store,
	ev orchestrator.Event,
	reader *bufio.Reader,
	autoApprove bool,
	strategyFlag string,
	defaultStrategy string,
) error {
	switch ev.State {
	case store.StateAwaitingAnswers:
		raw, err := st.ReadArtifact(ev.RunID, "03-questions.json")
		if err != nil {
			return fmt.Errorf("read 03-questions.json: %w", err)
		}
		var qr contracts.QuestionsReport
		if err := json.Unmarshal(raw, &qr); err != nil {
			return fmt.Errorf("parse 03-questions.json: %w", err)
		}
		ans := &contracts.AnswersReport{
			SchemaVersion: 1,
			RunID:         ev.RunID,
			AnsweredAt:    time.Now().UTC().Format(time.RFC3339),
			Answers:       make([]contracts.Answer, 0, len(qr.Questions)),
		}
		for _, q := range qr.Questions {
			if autoApprove {
				selected := []string{}
				if q.Default != "" {
					selected = []string{q.Default}
				} else if len(q.Options) > 0 {
					selected = []string{q.Options[0]}
				}
				ans.Answers = append(ans.Answers, contracts.Answer{
					QuestionID:      q.ID,
					SelectedOptions: selected,
					CustomNote:      "auto-approved default",
				})
				continue
			}
			fmt.Printf("\n[%s] (%s) %s\n  Why: %s\n", q.ID, q.Project, q.Question, q.WhyItMatters)
			if len(q.Options) > 0 {
				fmt.Printf("  Options: %s\n", strings.Join(q.Options, " | "))
			}
			fmt.Printf("  Answer [default: %s]: ", q.Default)
			line, _ := reader.ReadString('\n')
			line = strings.TrimSpace(line)
			if line == "" {
				line = q.Default
			}
			ans.Answers = append(ans.Answers, contracts.Answer{
				QuestionID:      q.ID,
				SelectedOptions: []string{line},
			})
		}
		for _, a := range qr.Assumptions {
			if autoApprove {
				ans.AssumptionDecisions = append(ans.AssumptionDecisions, contracts.AssumptionDecision{
					AssumptionID: a.ID,
					Text:         a.Text,
					Confirmed:    true,
				})
				continue
			}
			fmt.Printf("\n[Premissa %s · %s] %s\n", a.ID, a.Confidence, a.Text)
			if a.Evidence != "" {
				fmt.Printf("  Evidência: %s\n", a.Evidence)
			}
			fmt.Print("  Confirmar premissa? [Y/n]: ")
			line, _ := reader.ReadString('\n')
			confirmed := !strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "n")
			ans.AssumptionDecisions = append(ans.AssumptionDecisions, contracts.AssumptionDecision{
				AssumptionID: a.ID,
				Text:         a.Text,
				Confirmed:    confirmed,
			})
		}
		return sess.SubmitAnswers(ans)

	case store.StateAwaitingSpecApproval:
		if autoApprove {
			return sess.SubmitSpecDecision(orchestrator.SpecDecision{Action: "approve", Approved: true, AllowOversize: false})
		}
		specPath := filepath.Join(st.RunDir(ev.RunID), "05-spec.md")
		if ev.LegacyOversize != "" {
			fmt.Printf("\nWARNING: Spec at %s exceeds legacy slice limits (%s).\nExplicitly approve oversize, revise ('dividir em etapas'), or cancel? [A]pprove-oversize / [r]evise / [c]ancel: ", specPath, ev.LegacyOversize)
			line, _ := reader.ReadString('\n')
			switch strings.TrimSpace(line) {
			case "A", "approve-oversize":
				return sess.SubmitSpecDecision(orchestrator.SpecDecision{Action: "approve", Approved: true, AllowOversize: true})
			case "r", "R", "revise":
				fmt.Print("Revision feedback: ")
				fb, _ := reader.ReadString('\n')
				return sess.SubmitSpecDecision(orchestrator.SpecDecision{Action: "revise", Feedback: strings.TrimSpace(fb)})
			default:
				return sess.SubmitSpecDecision(orchestrator.SpecDecision{Action: "cancel"})
			}
		}
		fmt.Printf("\nSpec ready at %s\nApprove? [a]pprove / [r]evise / [c]ancel: ", specPath)
		line, _ := reader.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "a", "approve", "y", "yes", "":
			return sess.SubmitSpecDecision(orchestrator.SpecDecision{Action: "approve", Approved: true})
		case "r", "revise":
			fmt.Print("Revision feedback: ")
			fb, _ := reader.ReadString('\n')
			return sess.SubmitSpecDecision(orchestrator.SpecDecision{Action: "revise", Feedback: strings.TrimSpace(fb)})
		default:
			return sess.SubmitSpecDecision(orchestrator.SpecDecision{Action: "cancel"})
		}

	case store.StateAwaitingDeliveryApproval:
		chosen := strings.TrimSpace(strategyFlag)
		if chosen == "" {
			chosen = defaultStrategy
		}
		if autoApprove {
			return sess.SubmitDeliveryDecision(orchestrator.DeliveryDecision{Strategy: chosen})
		}
		fmt.Printf("\nDelivery strategy [commit_push_pr | commit_push | commit_only | discard] (default: %s): ", chosen)
		line, _ := reader.ReadString('\n')
		line = strings.TrimSpace(line)
		if line != "" {
			chosen = line
		}
		return sess.SubmitDeliveryDecision(orchestrator.DeliveryDecision{Strategy: chosen})
	}
	return nil
}

func runInitRepo(args []string) error {
	fs := flag.NewFlagSet("init-repo", flag.ContinueOnError)
	homeFlag := fs.String("home", "", "override KODA home directory (default ~/.koda)")
	agentFlag := fs.String("agent", "", "override active_agent from config.yaml")
	force := fs.Bool("force", false, "overwrite existing AGENTS.md / .koda/ files")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if fs.NArg() < 1 {
		return fmt.Errorf("project id is required, e.g. koda init-repo my-project")
	}
	projectID := fs.Arg(0)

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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	res, err := orchestrator.InitRepo(ctx, orchestrator.Dependencies{
		Config:       cfg,
		ProjectsFile: pf,
		HomeDir:      homeDir,
		SkillsDir:    filepath.Join(homeDir, "skills"),
		Runner:       runner,
	}, orchestrator.InitRepoOptions{
		ProjectID: projectID,
		Force:     *force,
	})
	if err != nil {
		return err
	}

	fmt.Printf("Initialized .koda/ memory for @%s (%s)\n", res.ProjectID, res.RepoPath)
	fmt.Printf("  created: %v\n", res.Created)
	fmt.Printf("  skipped: %v\n", res.Skipped)
	return nil
}
