package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bitrail/internal/core/bus"
	"bitrail/internal/core/engine"
	"bitrail/internal/core/repo"
	"bitrail/internal/core/router"
	"bitrail/internal/server"
	"bitrail/internal/store"
	"bitrail/internal/tui"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "bitrail: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "tui" {
		cp, cleanup, err := openControlPlane()
		if err != nil {
			return err
		}
		defer cleanup()
		return tui.Run(cp)
	}

	switch args[0] {
	case "doctor":
		return cmdDoctor(args[1:])
	case "triage":
		return cmdTriage(args[1:])
	case "run":
		return cmdRun(args[1:])
	case "demands":
		return cmdDemands(args[1:])
	case "worktree":
		return cmdWorktree(args[1:])
	case "ui", "serve":
		return cmdUI(args[1:])
	case "complete":
		return cmdComplete(args[1:])
	case "version", "-v", "--version":
		fmt.Println("BitRail v3 (Control Plane & Live PTY Multiplexer)")
		return nil
	case "-h", "--help", "help":
		printHelp()
		return nil
	default:
		return fmt.Errorf("unknown subcommand %q (use: tui, ui, doctor, triage, run, demands, worktree, version)", args[0])
	}
}

func openControlPlane() (*engine.ControlPlane, func(), error) {
	cfgDir := repo.DefaultConfigDir()
	gcfg, err := repo.LoadGlobalConfig(filepath.Join(cfgDir, "config.json"))
	if err != nil {
		return nil, nil, err
	}
	st, err := store.Open(filepath.Join(cfgDir, "bitrail.db"))
	if err != nil {
		return nil, nil, err
	}
	evBus := bus.New()
	cp, err := engine.New(engine.Options{
		GlobalConfig: gcfg,
		Store:        st,
		Bus:          evBus,
		Notifier:     engine.TerminalNotifier{Out: os.Stderr},
		LogsDir:      filepath.Join(cfgDir, "logs"),
	})
	if err != nil {
		evBus.Close()
		_ = st.Close()
		return nil, nil, err
	}
	cleanup := func() {
		cp.Shutdown()
		evBus.Close()
		_ = st.Close()
	}
	return cp, cleanup, nil
}

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	doBootstrap := fs.Bool("bootstrap", false, "run idempotent RF-01 bootstrap if repository is uninitialized")
	force := fs.Bool("force", false, "overwrite existing Repo-as-Authority files during bootstrap")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	target := "."
	if fs.NArg() > 0 {
		arg := fs.Arg(0)
		if strings.HasPrefix(arg, "@") {
			gcfg, err := repo.LoadGlobalConfig("")
			if err != nil {
				return err
			}
			_, p, ok := gcfg.ResolveProject(arg)
			if !ok {
				return fmt.Errorf("unknown project %s", arg)
			}
			target = p
		} else {
			target = arg
		}
	}

	if *doBootstrap {
		res, err := repo.Bootstrap(context.Background(), target, repo.BootstrapOptions{Force: *force})
		if err != nil {
			return err
		}
		fmt.Printf("Bootstrapped %s (created: %v, kept: %v)\n", target, res.Created, res.Kept)
	}

	st := repo.HealthCheck(target)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(st)
	}
	status := "HEALTHY"
	if !st.Healthy {
		status = "NEEDS BOOTSTRAP"
	}
	fmt.Printf("Repo   : %s\nStatus : %s\nConfig : present=%v legacy_v1=%v\nAgents : %v\nMemory : %v\n",
		st.RepoPath, status, st.ConfigPresent, st.FromLegacyV1, st.AgentsPresent, st.MemoryPresent)
	for _, iss := range st.Issues {
		fmt.Printf("  - %s\n", iss)
	}
	return nil
}

func cmdTriage(args []string) error {
	fs := flag.NewFlagSet("triage", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output full JSON plan")
	laneOv := fs.String("lane", "", "override lane (inspect|fast|plan|cross)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	prompt := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if prompt == "" {
		return fmt.Errorf("usage: bitrail triage [--json] \"@project <prompt>\"")
	}

	cp, cleanup, err := openControlPlane()
	if err != nil {
		return err
	}
	defer cleanup()

	var ov *router.Override
	if *laneOv != "" {
		ov = &router.Override{Lane: router.Lane(*laneOv)}
	}
	prev, err := cp.PreviewPlan(prompt, ov)
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(prev)
	}
	fmt.Println(prev.SummaryOneLine)
	if prev.NeedsBootstrap {
		fmt.Println("Note: target repo needs bootstrap (`bitrail doctor --bootstrap`).")
	}
	for _, r := range prev.Plan.Reasons {
		fmt.Printf("  - %s\n", r)
	}
	return nil
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	agent := fs.String("agent", "", "override CLI agent (claude|agy|codex)")
	autoBoot := fs.Bool("auto-bootstrap", true, "auto-bootstrap uninitialized repos")
	autoApprove := fs.Bool("auto-approve", true, "skip awaiting_approval checkpoint in CLI mode")
	if err := fs.Parse(args); err != nil {
		return err
	}
	prompt := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if prompt == "" {
		return fmt.Errorf("usage: bitrail run \"@project <prompt>\"")
	}

	cp, cleanup, err := openControlPlane()
	if err != nil {
		return err
	}
	defer cleanup()

	evCh, unsub := cp.Bus().Subscribe(64)
	defer unsub()

	dem, err := cp.Submit(context.Background(), engine.SubmitRequest{
		Prompt:        prompt,
		Agent:         *agent,
		AutoBootstrap: *autoBoot,
		AutoApprove:   *autoApprove,
	})
	if err != nil {
		return err
	}
	fmt.Printf("Started demand %s (lane=%s, agent=%s)\n", dem.ID, dem.Lane, dem.Agent)
	for ev := range evCh {
		if ev.DemandID != dem.ID {
			continue
		}
		if ev.Message != "" {
			fmt.Printf("[%s] %s\n", ev.Type, ev.Message)
		}
		if ev.Type == bus.EventSessionNeedsInput {
			if err := tui.AttachWaiting(cp, dem.ID); err != nil {
				return err
			}
		}
		if ev.Type == bus.EventDemandDone || ev.Type == bus.EventDemandBlocked || ev.Type == bus.EventDemandFailed || ev.Type == bus.EventDemandCancelled {
			return nil
		}
	}
	return nil
}

func cmdDemands(args []string) error {
	cp, cleanup, err := openControlPlane()
	if err != nil {
		return err
	}
	defer cleanup()

	list, err := cp.ListDemands(context.Background(), 30)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("No demands recorded in SQLite yet.")
		return nil
	}
	fmt.Printf("%-20s %-14s %-7s %-18s %-6s %s\n", "ID", "PROJECTS", "LANE", "PHASE", "RETRY", "BRANCH")
	for _, d := range list {
		fmt.Printf("%-20s %-14s %-7s %-18s %-6d %s\n",
			d.ID, strings.Join(d.Projects, ","), d.Lane, d.Phase, d.GateRetries, d.Branch)
	}
	return nil
}

func cmdWorktree(args []string) error {
	if len(args) < 2 || args[0] != "clean" {
		return fmt.Errorf("usage: bitrail worktree clean <demand_id> [--force]")
	}
	fs := flag.NewFlagSet("worktree clean", flag.ContinueOnError)
	force := fs.Bool("force", false, "remove even if worktree has uncommitted changes")
	if err := fs.Parse(args[2:]); err != nil {
		return err
	}
	cp, cleanup, err := openControlPlane()
	if err != nil {
		return err
	}
	defer cleanup()
	if err := cp.CleanupWorktree(context.Background(), args[1], *force); err != nil {
		return err
	}
	fmt.Printf("Cleaned worktree for %s\n", args[1])
	return nil
}

func cmdUI(args []string) error {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:7788", "local HTTP + SSE bind address")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cp, cleanup, err := openControlPlane()
	if err != nil {
		return err
	}
	defer cleanup()
	fmt.Printf("BitRail Mission Control Web UI listening on http://%s\n", *addr)
	return server.New(cp).ListenAndServe(context.Background(), *addr)
}

func cmdComplete(args []string) error {
	prefix := ""
	if len(args) > 0 {
		prefix = strings.ToLower(strings.TrimSpace(args[0]))
	}
	var candidates []string
	if !strings.HasPrefix(prefix, "@") {
		for _, sub := range []string{"tui", "ui", "doctor", "triage", "run", "demands", "worktree", "version", "help"} {
			if prefix == "" || strings.HasPrefix(sub, prefix) {
				candidates = append(candidates, sub)
			}
		}
	}
	if gcfg, err := repo.LoadGlobalConfig(""); err == nil && gcfg != nil {
		for _, alias := range gcfg.SortedAliases() {
			tok := "@" + alias
			if prefix == "" || strings.HasPrefix(strings.ToLower(tok), prefix) {
				candidates = append(candidates, tok)
			}
		}
	}
	for _, c := range candidates {
		fmt.Println(c)
	}
	return nil
}

func printHelp() {
	fmt.Println(`BitRail v3 Control Plane — Autonomous Outer Loop & Live PTY Multiplexer

Usage:
  bitrail [tui]                           Launch Bubble Tea Mission Control Cockpit
  bitrail ui [--addr 127.0.0.1:7788]      Launch local Web UI + HTTP/SSE Control Plane
  bitrail doctor [@proj|dir] [--bootstrap] Check Repo-as-Authority health / run idempotent bootstrap
  bitrail triage [--json] "<prompt>"      Run zero-token Auto-Triage & preview ExecutionPlan
  bitrail run "<prompt>"                  Submit & stream a demand via Control Plane
  bitrail demands                         List demands persisted in SQLite (WAL)
  bitrail worktree clean <id> [--force]   Safely clean a demand worktree`)
}
