package agents

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"bitrail/internal/config"
	"bitrail/internal/contracts"
)

// TestHelperProcess acts as a deterministic fake CLI subprocess for unit tests.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	defer os.Exit(0)

	mode := os.Getenv("FAKE_CLI_MODE")
	stdinBytes, _ := io.ReadAll(os.Stdin)
	stdinText := string(stdinBytes)

	switch mode {
	case "stream-json":
		fmt.Println(`{"type":"system","subtype":"init"}`)
		fmt.Println(`{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello "}}`)
		fmt.Println(`{"type":"content_block_delta","delta":{"type":"text_delta","text":"BitRail"}}`)
		fmt.Println(`{"type":"tool_use","name":"read_file"}`)
		fmt.Println(`{"type":"result","result":"Hello BitRail"}`)
		fmt.Fprintln(os.Stderr, "stderr diagnostic line")

	case "codex-json":
		fmt.Println(`{"type":"thread.started"}`)
		fmt.Println(`{"type":"item.completed","item":{"type":"agent_message","text":"Codex reply line"}}`)

	case "agy-json":
		fmt.Println(`{"event":"init","conversation_id":"conv-1","init":{"model":"gemini-4-neon-medium"}}`)
		fmt.Println(`{"event":"step_update","step_update":{"step_index":0,"state":"DONE","step_type":"user_input"}}`)
		fmt.Println(`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"read_file"}}`)
		fmt.Println(`{"event":"step_update","step_update":{"step_index":2,"state":"ACTIVE","step_type":"agent_response","text_delta":"Hello "}}`)
		fmt.Println(`{"event":"step_update","step_update":{"step_index":2,"state":"DONE","step_type":"agent_response","text_delta":"AGY"}}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","response":"Hello AGY"}}`)

	case "huge-line":
		// A single 6 MiB line (above maxScannerLineBytes) followed by a valid contract.
		w := bufio.NewWriterSize(os.Stdout, 1<<20)
		_, _ = w.WriteString(strings.Repeat("x", 6*1024*1024))
		_ = w.WriteByte('\n')
		_, _ = w.WriteString(contracts.JSONStartMarker + "\n")
		_, _ = w.WriteString(`{"schema_version":1,"run_id":"2026-11-28_01-test","status":"ready_for_spec","affected_projects":["api"],"discovered_files":[],"referenced_past_specs":[],"assumptions":[],"questions":[]}` + "\n")
		_, _ = w.WriteString(contracts.JSONEndMarker + "\n")
		_ = w.Flush()

	case "md-trailing-comma":
		counterFile := os.Getenv("FAKE_COUNTER_FILE")
		count := 0
		if data, err := os.ReadFile(counterFile); err == nil {
			count, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
		_ = os.WriteFile(counterFile, []byte(strconv.Itoa(count+1)), 0o644)
		for i := 0; i < 200; i++ {
			fmt.Printf("- discovery note %03d: lorem ipsum dolor sit amet consectetur\n", i)
		}
		fmt.Println(contracts.JSONStartMarker)
		fmt.Println(`{"schema_version":1,"run_id":"2026-11-28_01-test","status":"ready_for_spec","affected_projects":["api",],"discovered_files":[],"referenced_past_specs":[],"assumptions":[],"questions":[],}`)
		fmt.Println(contracts.JSONEndMarker)

	case "empty-with-stderr":
		fmt.Fprintln(os.Stderr, "permission denied in headless mode")

	case "plain":
		fmt.Println("Plain line 1")
		fmt.Println("Plain line 2")

	case "sleep-with-child":
		pidFile := os.Getenv("FAKE_CHILD_PID_FILE")
		child := exec.Command(os.Args[0], "-test.run=TestHelperProcess")
		child.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1", "FAKE_CLI_MODE=grandchild")
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, "failed to start grandchild:", err)
			os.Exit(2)
		}
		if pidFile != "" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(child.Process.Pid)), 0o644)
		}
		fmt.Println(`{"type":"text","text":"started"}`)
		time.Sleep(30 * time.Second)

	case "grandchild":
		time.Sleep(30 * time.Second)

	case "repair-json":
		counterFile := os.Getenv("FAKE_COUNTER_FILE")
		failAlways := os.Getenv("FAKE_FAIL_ALWAYS") == "1"
		count := 0
		if data, err := os.ReadFile(counterFile); err == nil {
			count, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
		count++
		_ = os.WriteFile(counterFile, []byte(strconv.Itoa(count)), 0o644)

		if os.Getenv("FAKE_EMIT_USAGE") == "1" {
			fmt.Println(`{"type":"result","subtype":"success","num_turns":1,"total_cost_usd":0.5,"usage":{"input_tokens":10,"output_tokens":2}}`)
		}
		if failAlways || count == 1 {
			fmt.Println("<<<BITRAIL_JSON_START>>>")
			fmt.Println(`{"schema_version": 1, "run_id": "2026-11-28_01-test", "status": "ready_for_spec", "questions": [broken}`)
			fmt.Println("<<<BITRAIL_JSON_END>>>")
			return
		}

		// Verify the repair prompt actually sent the parser error back.
		if !strings.Contains(stdinText, "Error:") {
			fmt.Fprintln(os.Stderr, "expected repair prompt to contain Error:")
			os.Exit(3)
		}
		fmt.Println("<<<BITRAIL_JSON_START>>>")
		fmt.Println(`{"schema_version":1,"run_id":"2026-11-28_01-test","status":"ready_for_spec","affected_projects":["api"],"discovered_files":[],"referenced_past_specs":[],"assumptions":[],"questions":[]}`)
		fmt.Println("<<<BITRAIL_JSON_END>>>")
	}
}

func newFakeRunner(t *testing.T, mode string, extraEnv ...string) *CLIRunner {
	t.Helper()
	cfg := config.AgentConfig{
		Enabled:      true,
		Binary:       os.Args[0],
		HeadlessArgs: []string{"-test.run=TestHelperProcess"},
		Models: config.AgentModelsConfig{
			Orchestrator: "fake-orch",
			Executor:     "fake-exec",
		},
	}
	r, err := NewRunner("fake", cfg)
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}
	_ = mode
	_ = extraEnv
	return r
}

func fakeEnv(mode string, extra ...string) []string {
	env := []string{
		"GO_WANT_HELPER_PROCESS=1",
		"FAKE_CLI_MODE=" + mode,
	}
	return append(env, extra...)
}

func TestBuildArgsAllAdapters(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, false); err != nil {
		t.Fatalf("InitHome: %v", err)
	}
	cfg, err := config.LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	// Claude orchestrator read-only
	claude, err := NewRunner("claude", cfg.Agents["claude"])
	if err != nil {
		t.Fatalf("claude runner: %v", err)
	}
	args, model, err := claude.BuildArgs(Request{
		Role:    RoleOrchestrator,
		Mode:    ModeReadOnly,
		AddDirs: []string{"/repo/a", "/repo/b"},
	})
	if err != nil {
		t.Fatalf("claude BuildArgs: %v", err)
	}
	wantClaude := []string{
		"-p", "--output-format", "stream-json", "--verbose",
		"--model", "opus",
		"--permission-mode", "plan",
		"--add-dir", "/repo/a",
		"--add-dir", "/repo/b",
	}
	if model != "opus" || !reflect.DeepEqual(args, wantClaude) {
		t.Fatalf("claude args=%v model=%q, want args=%v model=opus", args, model, wantClaude)
	}

	// Agy executor execute
	agy, err := NewRunner("agy", cfg.Agents["agy"])
	if err != nil {
		t.Fatalf("agy runner: %v", err)
	}
	args, model, err = agy.BuildArgs(Request{
		Role:    RoleExecutor,
		Mode:    ModeExecute,
		AddDirs: []string{"/repo/a"},
	})
	if err != nil {
		t.Fatalf("agy BuildArgs: %v", err)
	}
	wantAgy := []string{
		"--input-format", "text", "--output-format", "stream-json",
		"--model", "gemini-4-hydrogen-medium",
		"--mode", "accept-edits", "--dangerously-skip-permissions",
		"--add-dir", "/repo/a",
	}
	if model != "gemini-4-hydrogen-medium" || !reflect.DeepEqual(args, wantAgy) {
		t.Fatalf("agy args=%v model=%q, want args=%v model=gemini-4-hydrogen-medium", args, model, wantAgy)
	}

	// Codex default mode (must default to read_only for safety)
	codex, err := NewRunner("codex", cfg.Agents["codex"])
	if err != nil {
		t.Fatalf("codex runner: %v", err)
	}
	args, model, err = codex.BuildArgs(Request{
		Role: RoleOrchestrator,
	})
	if err != nil {
		t.Fatalf("codex BuildArgs: %v", err)
	}
	wantCodex := []string{
		"exec", "--json",
		"-m", "gpt-astra",
		"--sandbox", "read-only",
	}
	if model != "gpt-astra" || !reflect.DeepEqual(args, wantCodex) {
		t.Fatalf("codex args=%v model=%q, want args=%v model=gpt-astra", args, model, wantCodex)
	}
}

func TestStreamingJSONAndPlainFallback(t *testing.T) {
	r := newFakeRunner(t, "stream-json")

	// 1. Claude stream-json
	evCh, resCh := r.Run(context.Background(), Request{
		Prompt: "hi",
		Env:    fakeEnv("stream-json"),
	})
	var sawTool, sawStderr bool
	for ev := range evCh {
		if ev.Type == EventTool {
			sawTool = true
		}
		if ev.Type == EventStderr {
			sawStderr = true
		}
	}
	res := <-resCh
	if res.Err != nil {
		t.Fatalf("stream-json err: %v", res.Err)
	}
	if res.Output != "Hello BitRail" {
		t.Fatalf("expected non-duplicated output 'Hello BitRail', got %q", res.Output)
	}
	if !sawTool || !sawStderr {
		t.Fatalf("expected tool and stderr events: sawTool=%v sawStderr=%v", sawTool, sawStderr)
	}

	// 2. Codex JSONL
	evCh, resCh = r.Run(context.Background(), Request{
		Prompt: "hi",
		Env:    fakeEnv("codex-json"),
	})
	for range evCh {
	}
	res = <-resCh
	if res.Err != nil || !strings.Contains(res.Output, "Codex reply line") {
		t.Fatalf("codex-json unexpected result: output=%q err=%v", res.Output, res.Err)
	}

	// 3. Agy stream-json (event-based envelope)
	evCh, resCh = r.Run(context.Background(), Request{
		Prompt: "hi",
		Env:    fakeEnv("agy-json"),
	})
	var sawAgyTool string
	for ev := range evCh {
		if ev.Type == EventTool {
			sawAgyTool = ev.Text
		}
	}
	res = <-resCh
	if res.Err != nil {
		t.Fatalf("agy-json err: %v", res.Err)
	}
	if res.Output != "Hello AGY" {
		t.Fatalf("expected non-duplicated agy output 'Hello AGY', got %q", res.Output)
	}
	if sawAgyTool != "read_file" {
		t.Fatalf("expected tool_name 'read_file' from agy-json stream, got %q", sawAgyTool)
	}

	// 4. Plain-text fallback
	evCh, resCh = r.Run(context.Background(), Request{
		Prompt: "hi",
		Env:    fakeEnv("plain"),
	})
	for range evCh {
	}
	res = <-resCh
	if res.Err != nil || strings.TrimSpace(res.Output) != "Plain line 1\nPlain line 2" {
		t.Fatalf("plain fallback unexpected result: output=%q err=%v", res.Output, res.Err)
	}
}

func TestTimeoutAndCancelKillProcessGroupNoOrphans(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
		r := newFakeRunner(t, "sleep-with-child")
		evCh, resCh := r.Run(context.Background(), Request{
			Timeout: 1500 * time.Millisecond,
			Env:     fakeEnv("sleep-with-child", "FAKE_CHILD_PID_FILE="+pidFile),
		})
		for range evCh {
		}
		res := <-resCh
		if !res.TimedOut || !errors.Is(res.Err, context.DeadlineExceeded) {
			t.Fatalf("expected timeout error, got timedOut=%v err=%v", res.TimedOut, res.Err)
		}
		assertGrandchildDead(t, pidFile)
	})

	t.Run("cancel", func(t *testing.T) {
		pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
		r := newFakeRunner(t, "sleep-with-child")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		evCh, resCh := r.Run(ctx, Request{
			Env: fakeEnv("sleep-with-child", "FAKE_CHILD_PID_FILE="+pidFile),
		})
		// Wait until child emits "started" so grandchild is definitely spawned.
		for ev := range evCh {
			if ev.Type == EventText && strings.Contains(ev.Text, "started") {
				cancel()
			}
		}
		res := <-resCh
		if !res.Cancelled || !errors.Is(res.Err, context.Canceled) {
			t.Fatalf("expected cancel error, got cancelled=%v err=%v", res.Cancelled, res.Err)
		}
		assertGrandchildDead(t, pidFile)
	})
}

func assertGrandchildDead(t *testing.T, pidFile string) {
	t.Helper()
	data, err := os.ReadFile(pidFile)
	if err != nil {
		// If timeout hit before grandchild wrote its PID, nothing orphaned.
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return
	}

	// Give the OS a brief moment to reap the killed process.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !isProcessAlive(pid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("orphan grandchild process %d is still alive after killProcGroup", pid)
}

func isProcessAlive(pid int) bool {
	if runtime.GOOS == "windows" {
		out, err := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/NH").Output()
		if err != nil {
			return false
		}
		return strings.Contains(string(out), strconv.Itoa(pid))
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), strconv.Itoa(pid))
}

func TestRunJSONRepairRetryAndCap(t *testing.T) {
	// 1. Succeeds on 1st repair retry (attempt 2).
	counterFile := filepath.Join(t.TempDir(), "counter.txt")
	r := newFakeRunner(t, "repair-json")

	parsed, _, err := RunJSON(
		context.Background(),
		r,
		Request{
			Prompt: "initial prompt",
			Mode:   ModeReadOnly,
			Env:    fakeEnv("repair-json", "FAKE_COUNTER_FILE="+counterFile),
		},
		(*contracts.QuestionsReport).Validate,
		JSONRunOptions{MaxRepairRetries: 2},
	)
	if err != nil {
		t.Fatalf("RunJSON repair should succeed: %v", err)
	}
	if parsed.Status != "ready_for_spec" || parsed.RunID != "2026-11-28_01-test" {
		t.Fatalf("unexpected parsed contract: %+v", parsed)
	}
	countBytes, _ := os.ReadFile(counterFile)
	if strings.TrimSpace(string(countBytes)) != "2" {
		t.Fatalf("expected 2 total calls (1 initial + 1 repair), got %s", strings.TrimSpace(string(countBytes)))
	}

	// 2. Always malformed -> hard cap at 1 initial + 2 repairs = 3 calls even if caller passes 99.
	counterFail := filepath.Join(t.TempDir(), "counter_fail.txt")
	_, _, err = RunJSON(
		context.Background(),
		r,
		Request{
			Prompt: "initial prompt",
			Mode:   ModeReadOnly,
			Env:    fakeEnv("repair-json", "FAKE_COUNTER_FILE="+counterFail, "FAKE_FAIL_ALWAYS=1"),
		},
		(*contracts.QuestionsReport).Validate,
		JSONRunOptions{MaxRepairRetries: 99},
	)
	if err == nil {
		t.Fatal("expected error when JSON remains malformed after max repair retries")
	}
	countBytes, _ = os.ReadFile(counterFail)
	if strings.TrimSpace(string(countBytes)) != "3" {
		t.Fatalf("expected hard cap of 3 total calls (1 + max 2 repairs), got %s", strings.TrimSpace(string(countBytes)))
	}

	// 3. Empty stdout with stderr -> fail fast with stderr reason instead of burning repair retries.
	_, _, err = RunJSON(
		context.Background(),
		r,
		Request{
			Prompt: "initial prompt",
			Mode:   ModeReadOnly,
			Env:    fakeEnv("empty-with-stderr"),
		},
		(*contracts.QuestionsReport).Validate,
		JSONRunOptions{MaxRepairRetries: 2},
	)
	if err == nil || !strings.Contains(err.Error(), "permission denied in headless mode") {
		t.Fatalf("expected fast-fail with stderr message, got: %v", err)
	}
}

// TestRealCLIReadOnly executes a real read-only -p invocation when BitRail_REAL_AGENT_TEST=1.
func TestRealCLIReadOnly(t *testing.T) {
	if os.Getenv("BitRail_REAL_AGENT_TEST") != "1" {
		t.Skip("set BitRail_REAL_AGENT_TEST=1 to run live read-only -p integration test")
	}

	home := filepath.Join(t.TempDir(), ".bitrail")
	if _, err := config.InitHome(home, false); err != nil {
		t.Fatalf("InitHome: %v", err)
	}
	cfg, err := config.LoadConfig(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	agentName := os.Getenv("BitRail_REAL_AGENT")
	if agentName == "" {
		agentName = "claude"
	}
	agCfg, ok := cfg.Agents[agentName]
	if !ok {
		t.Fatalf("unknown agent %q", agentName)
	}

	runner, err := NewRunner(agentName, agCfg)
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}
	if _, err := runner.CheckBinary(); err != nil {
		t.Skipf("binary for %s not found: %v", agentName, err)
	}

	evCh, resCh := runner.Run(context.Background(), Request{
		Prompt:  "Reply with exactly the single word: PONG",
		Role:    RoleExecutor,
		Mode:    ModeReadOnly,
		Timeout: 45 * time.Second,
	})
	for range evCh {
	}
	res := <-resCh
	if res.Err != nil {
		t.Fatalf("real CLI read-only run failed: err=%v stderr=%s", res.Err, res.Stderr)
	}
	if !strings.Contains(strings.ToUpper(res.Output), "PONG") {
		t.Fatalf("expected PONG in output, got: %q", res.Output)
	}
}

func TestRunDrainsHugeLineAndExtractsJSON(t *testing.T) {
	r := newFakeRunner(t, "huge-line")
	start := time.Now()
	parsed, res, err := RunJSON(
		context.Background(),
		r,
		Request{
			Prompt:  "p",
			Mode:    ModeReadOnly,
			Timeout: 20 * time.Second,
			Env:     fakeEnv("huge-line"),
		},
		(*contracts.QuestionsReport).Validate,
		JSONRunOptions{MaxRepairRetries: 0},
	)
	if err != nil {
		t.Fatalf("RunJSON with huge line failed after %s: %v (timedOut=%v)", time.Since(start), err, res.TimedOut)
	}
	if res.TimedOut {
		t.Fatal("run must not time out on a huge line")
	}
	if parsed.Status != "ready_for_spec" {
		t.Fatalf("unexpected contract: %+v", parsed)
	}
	if !strings.Contains(res.RawOutput, "…[truncated ") {
		t.Fatal("expected the huge line to be emitted truncated")
	}
}

func TestScanLinesLimitTruncatesAndKeepsDraining(t *testing.T) {
	input := "short\r\n" + strings.Repeat("a", 25) + "\n" + strings.Repeat("b", 10) + "\nlast-no-newline"
	var got []string
	if err := scanLinesLimit(strings.NewReader(input), 10, func(l string) { got = append(got, l) }); err != nil {
		t.Fatalf("scanLinesLimit: %v", err)
	}
	want := []string{"short", "aaaaaaaaaa…[truncated 15 bytes]", "bbbbbbbbbb", "last-no-ne…[truncated 5 bytes]"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	readErr := errors.New("boom")
	r := io.MultiReader(strings.NewReader("ok\npartial"), iotestErrReader{readErr})
	got = nil
	err := scanLinesLimit(r, 1024, func(l string) { got = append(got, l) })
	if !errors.Is(err, readErr) || !reflect.DeepEqual(got, []string{"ok", "partial"}) {
		t.Fatalf("err=%v got=%q", err, got)
	}
}

type iotestErrReader struct{ err error }

func (e iotestErrReader) Read([]byte) (int, error) { return 0, e.err }

func TestRunJSONDeterministicRepairSkipsLLM(t *testing.T) {
	counterFile := filepath.Join(t.TempDir(), "counter.txt")
	r := newFakeRunner(t, "md-trailing-comma")
	parsed, res, err := RunJSON(
		context.Background(),
		r,
		Request{Prompt: "p", Mode: ModeReadOnly, Env: fakeEnv("md-trailing-comma", "FAKE_COUNTER_FILE="+counterFile)},
		(*contracts.QuestionsReport).Validate,
		JSONRunOptions{MaxRepairRetries: 2},
	)
	if err != nil {
		t.Fatalf("RunJSON: %v", err)
	}
	if len(res.Output) < 10*1024 {
		t.Fatalf("fixture should emit >= 10 KB of markdown, got %d bytes", len(res.Output))
	}
	if len(parsed.AffectedProjects) != 1 || parsed.AffectedProjects[0] != "api" {
		t.Fatalf("unexpected contract: %+v", parsed)
	}
	data, _ := os.ReadFile(counterFile)
	if got := strings.TrimSpace(string(data)); got != "1" {
		t.Fatalf("expected exactly 1 runner call (deterministic repair), got %s", got)
	}
}

func TestBuildRepairPromptUsesTailAndSchema(t *testing.T) {
	head := "HEAD-SENTINEL " + strings.Repeat("markdown line\n", 1000)
	out := head + "TAIL-SENTINEL"
	prompt := buildRepairPrompt(out, errors.New("no valid JSON block found in output"), `{"schema_version": 1}`)
	if !strings.Contains(prompt, "TAIL-SENTINEL") {
		t.Fatal("repair excerpt must contain the end of the output")
	}
	if strings.Contains(prompt, "HEAD-SENTINEL") {
		t.Fatal("repair excerpt must not start at the beginning of a long output")
	}
	if !strings.Contains(prompt, "Expected JSON schema") || !strings.Contains(prompt, `{"schema_version": 1}`) {
		t.Fatal("repair prompt must include the schema hint")
	}

	withMarker := strings.Repeat("intro\n", 2000) + contracts.JSONStartMarker + "\n{\"broken\": }\n" + contracts.JSONEndMarker + "\nbye"
	prompt = buildRepairPrompt(withMarker, errors.New("bad"), "")
	if !strings.Contains(prompt, contracts.JSONStartMarker+"\n{\"broken\": }") || strings.Contains(prompt, "intro") {
		t.Fatalf("repair excerpt must start at the last JSON start marker:\n%s", prompt)
	}
	if strings.Contains(prompt, "Expected JSON schema") {
		t.Fatal("empty schema hint must not add a schema section")
	}
}

// claudeResultFixture is a real `claude -p --output-format stream-json --verbose` result line
// (trimmed of unrelated fields).
const claudeResultFixture = `{"type":"result","subtype":"success","is_error":false,"duration_ms":1514,"num_turns":1,"result":"ok","stop_reason":"end_turn","total_cost_usd":0.0550288,"usage":{"input_tokens":2,"cache_creation_input_tokens":13438,"cache_read_input_tokens":12328,"output_tokens":4,"output_tokens_details":{"thinking_tokens":0},"service_tier":"standard"},"modelUsage":{"claude-sonnet-5-5":{"inputTokens":2,"outputTokens":4,"costUSD":0.0550288}}}`

func TestStreamUsageParsing(t *testing.T) {
	var acc StreamAccumulator
	acc.IngestLine(`{"type":"content_block_delta","delta":{"type":"text_delta","text":"ok"}}`)
	acc.IngestLine(claudeResultFixture)
	u := acc.Usage()
	want := Usage{InputTokens: 2, OutputTokens: 4, CacheReadInputTokens: 12328, CacheCreationInputTokens: 13438, CostUSD: 0.0550288, NumTurns: 1, Calls: 1}
	if u != want {
		t.Fatalf("claude usage = %+v, want %+v", u, want)
	}
	if acc.Output() != "ok" {
		t.Fatalf("output changed by usage parsing: %q", acc.Output())
	}

	var codex StreamAccumulator
	codex.IngestLine(`{"type":"turn.completed","usage":{"input_tokens":100,"cached_input_tokens":80,"output_tokens":7}}`)
	codex.IngestLine(`{"type":"turn.completed","usage":{"input_tokens":50,"cached_input_tokens":0,"output_tokens":3}}`)
	if got := codex.Usage(); got.InputTokens != 150 || got.CacheReadInputTokens != 80 || got.OutputTokens != 10 || got.CostUSD != 0 {
		t.Fatalf("codex usage = %+v", got)
	}

	// agy result without a usage object: unknown format -> zero, never invented.
	var agy StreamAccumulator
	agy.IngestLine(`{"event":"result","result":{"conversation_id":"c","status":"SUCCESS","response":"Hello"}}`)
	if got := agy.Usage(); got != (Usage{Calls: 1}) {
		t.Fatalf("agy usage must stay zero, got %+v", got)
	}
}

func TestRunJSONSumsUsageAcrossRepairs(t *testing.T) {
	counterFile := filepath.Join(t.TempDir(), "counter.txt")
	r := newFakeRunner(t, "repair-json")
	_, res, err := RunJSON(
		context.Background(),
		r,
		Request{Prompt: "p", Mode: ModeReadOnly, Env: fakeEnv("repair-json", "FAKE_COUNTER_FILE="+counterFile, "FAKE_EMIT_USAGE=1")},
		(*contracts.QuestionsReport).Validate,
		JSONRunOptions{MaxRepairRetries: 2},
	)
	if err != nil {
		t.Fatalf("RunJSON: %v", err)
	}
	if res.Usage.Calls != 2 || res.Usage.InputTokens != 20 || res.Usage.CostUSD != 1.0 {
		t.Fatalf("total usage = %+v", res.Usage)
	}
	if res.RepairUsage.Calls != 1 || res.RepairUsage.InputTokens != 10 {
		t.Fatalf("repair usage = %+v", res.RepairUsage)
	}
}

func TestBuildArgsAllowedCommands(t *testing.T) {
	claude, err := NewRunner("claude", config.AgentConfig{
		Binary:     "claude",
		ModelFlag:  "--model",
		AddDirFlag: "--add-dir",
		Models:     config.AgentModelsConfig{Orchestrator: "opus", Executor: "sonnet"},
		Modes:      config.AgentModesConfig{ReadOnly: []string{"--permission-mode", "plan"}, Execute: []string{"--permission-mode", "acceptEdits"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	cmds := []string{"composer test:functional", " composer  test:functional ", "php -l a.php", "bad (x)", ""}

	args, _, err := claude.BuildArgs(Request{Role: RoleExecutor, Mode: ModeExecute, AllowedCommands: cmds, AddDirs: []string{"/r"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"--model", "sonnet", "--permission-mode", "acceptEdits",
		"--allowedTools", "Bash(composer test:functional:*)", "Bash(php -l a.php:*)",
		"--add-dir", "/r",
	}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("execute args=%v, want %v", args, want)
	}

	// Read-only without commands pre-authorizes nothing; with commands (INSPECT) it does.
	args, _, _ = claude.BuildArgs(Request{Role: RoleOrchestrator, Mode: ModeReadOnly})
	for _, a := range args {
		if a == "--allowedTools" {
			t.Fatalf("read_only args without commands must not carry --allowedTools: %v", args)
		}
	}
	args, _, _ = claude.BuildArgs(Request{Role: RoleOrchestrator, Mode: ModeReadOnly, AllowedCommands: []string{"git grep"}})
	if want := []string{"--model", "opus", "--permission-mode", "plan", "--allowedTools", "Bash(git grep:*)"}; !reflect.DeepEqual(args, want) {
		t.Fatalf("read_only args=%v, want %v", args, want)
	}

	// Explicitly disabled, and unknown CLIs without a flag: no rules.
	for _, ag := range []config.AgentConfig{
		{Binary: "claude", AllowedToolsFlag: "none"},
		{Binary: "agy", AllowedToolsFlag: "none"},
		{Binary: "codex"},
	} {
		ag.Models = config.AgentModelsConfig{Orchestrator: "o", Executor: "e"}
		r, _ := NewRunner("x", ag)
		args, _, _ := r.BuildArgs(Request{Role: RoleExecutor, Mode: ModeExecute, AllowedCommands: cmds})
		for _, a := range args {
			if strings.HasPrefix(a, "Bash(") || a == "--allowedTools" {
				t.Fatalf("%s: unexpected allowed rules %v", ag.Binary, args)
			}
		}
	}
}

func TestBuildArgsAllowedCommandsAgySettingsJSON(t *testing.T) {
	agy, err := NewRunner("agy", config.AgentConfig{
		Binary:    "agy",
		ModelFlag: "--model",
		Models:    config.AgentModelsConfig{Orchestrator: "neon", Executor: "hydrogen"},
		Modes:     config.AgentModesConfig{ReadOnly: []string{"--mode", "plan"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	args, _, err := agy.BuildArgs(Request{Role: RoleOrchestrator, Mode: ModeReadOnly, AllowedCommands: []string{"git grep", "ls", "ls", "bad (x)"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--model", "neon", "--mode", "plan", "--settings", `{"permissions":{"allow":["command(git grep)","command(ls)"]}}`}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("agy args=%v, want %v", args, want)
	}
}

// agy searches via its shell tool and auto-denies unlisted commands in headless mode: read-only
// calls without explicit commands get ReadOnlyCommands plus the one-command-per-call hint.
func TestAgyReadOnlyDefaultsToReadOnlyCommands(t *testing.T) {
	agy, err := NewRunner("agy", config.AgentConfig{
		Binary:    "agy",
		ModelFlag: "--model",
		Models:    config.AgentModelsConfig{Orchestrator: "neon", Executor: "hydrogen"},
		Modes:     config.AgentModesConfig{ReadOnly: []string{"--mode", "plan"}, Execute: []string{"--mode", "accept-edits"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	args, _, _ := agy.BuildArgs(Request{Role: RoleOrchestrator, Mode: ModeReadOnly})
	if len(args) < 6 || args[4] != "--settings" || !strings.Contains(args[5], `"command(git grep)"`) || !strings.Contains(args[5], `"command(ls)"`) {
		t.Fatalf("agy read_only args lack default allow-rules: %v", args)
	}
	for _, unsafe := range []string{"command(find)", "command(sed)", "command(xargs)"} {
		if strings.Contains(args[5], unsafe) {
			t.Fatalf("%s must not be pre-approved: %s", unsafe, args[5])
		}
	}
	args, _, _ = agy.BuildArgs(Request{Role: RoleExecutor, Mode: ModeExecute})
	if want := []string{"--model", "hydrogen", "--mode", "accept-edits"}; !reflect.DeepEqual(args, want) {
		t.Fatalf("agy execute args=%v, want %v", args, want)
	}

	caps := CapabilitiesForBinary("agy")
	if got, injected := effectiveAllowedCommands(Request{Mode: ModeReadOnly}, caps); !injected || len(got) != len(ReadOnlyCommands) {
		t.Fatalf("default not injected: %v %v", got, injected)
	}
	if _, injected := effectiveAllowedCommands(Request{Mode: ModeReadOnly, AllowedCommands: []string{"ls"}}, caps); injected {
		t.Fatal("explicit commands (INSPECT) must not be replaced")
	}
	if _, injected := effectiveAllowedCommands(Request{Mode: ModeReadOnly}, CapabilitiesForBinary("claude")); injected {
		t.Fatal("claude keeps its read-only args unchanged")
	}
	if hint := singleCommandShellHint([]string{"git grep"}); !strings.Contains(hint, "ONE simple command") || !strings.Contains(hint, "`git grep`") {
		t.Fatalf("hint = %q", hint)
	}
}
