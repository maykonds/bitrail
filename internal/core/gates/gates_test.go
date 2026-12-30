package gates

import (
	"context"
	"strings"
	"testing"

	"bitrail/internal/core/repo"
)

type scriptedRunner struct {
	results []CommandResult
	idx     int
}

func (r *scriptedRunner) Run(_ context.Context, _, cmd string) CommandResult {
	if r.idx >= len(r.results) {
		return CommandResult{Command: cmd, ExitCode: 1, OutputTail: "unexpected call"}
	}
	res := r.results[r.idx]
	res.Command = cmd
	r.idx++
	return res
}

func TestVerifyAndRetryPassesAfterResume(t *testing.T) {
	runner := &scriptedRunner{
		results: []CommandResult{
			{ExitCode: 1, OutputTail: "FAIL TestAdd: expected 4 got 5"},
			{ExitCode: 0, OutputTail: "PASS"},
		},
	}

	var receivedPrompt string
	out, err := VerifyAndRetry(context.Background(), VerifyRequest{
		DemandID:   "d-1",
		WorkDir:    t.TempDir(),
		Commands:   []repo.GateCommand{{Name: "test", Cmd: "go test ./..."}},
		MaxRetries: 2,
		Runner:     runner,
		ResumeFn: func(_ context.Context, attempt int, summary string) error {
			receivedPrompt = summary
			return nil
		},
	})
	if err != nil {
		t.Fatalf("VerifyAndRetry: %v", err)
	}
	if !out.Passed || out.CircuitBroken || out.RetriesUsed != 1 || out.Attempts != 2 {
		t.Fatalf("unexpected outcome: %+v", out)
	}
	if !strings.Contains(receivedPrompt, "FAIL TestAdd") {
		t.Fatalf("expected stderr excerpt in resume prompt, got %q", receivedPrompt)
	}
}

func TestVerifyAndRetryTripsCircuitBreaker(t *testing.T) {
	runner := &scriptedRunner{
		results: []CommandResult{
			{ExitCode: 1, OutputTail: "err 1"},
			{ExitCode: 1, OutputTail: "err 2"},
			{ExitCode: 1, OutputTail: "err 3"},
		},
	}

	resumes := 0
	out, err := VerifyAndRetry(context.Background(), VerifyRequest{
		DemandID:   "d-2",
		WorkDir:    t.TempDir(),
		Commands:   []repo.GateCommand{{Name: "lint", Cmd: "go vet ./..."}},
		MaxRetries: 2,
		Runner:     runner,
		ResumeFn: func(_ context.Context, _ int, _ string) error {
			resumes++
			return nil
		},
	})
	if err != nil {
		t.Fatalf("VerifyAndRetry: %v", err)
	}
	if out.Passed || !out.CircuitBroken || resumes != 2 || out.Attempts != 3 {
		t.Fatalf("expected circuit breaker tripped after 2 retries (3 attempts), got %+v resumes=%d", out, resumes)
	}
}
