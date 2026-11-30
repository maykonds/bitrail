package agents

import (
	"context"
	"fmt"
	"strings"

	"koda/internal/contracts"
)

const (
	// MaxJSONRepairRetries is the hard ceiling for malformed JSON repair attempts.
	MaxJSONRepairRetries = 2
	maxRepairExcerptLen  = 4096
)

// JSONRunOptions configures RunJSON[T] retry and streaming behavior.
type JSONRunOptions struct {
	MaxRepairRetries int
	OnEvent          func(StreamEvent)
}

// RunJSON invokes runner expecting a structured JSON contract wrapped in
// <<<KODA_JSON_START>>>...<<<KODA_JSON_END>>>. On parse/validation failure, it performs
// up to MaxRepairRetries (capped at 2) targeted repair calls sending only the malformed
// excerpt and the exact Go parser/validation error.
func RunJSON[T any](
	ctx context.Context,
	runner AgentRunner,
	req Request,
	validate func(*T) error,
	opts JSONRunOptions,
) (*T, Result, error) {
	maxRetries := opts.MaxRepairRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	if maxRetries > MaxJSONRepairRetries {
		maxRetries = MaxJSONRepairRetries
	}

	currentReq := req
	var lastRes Result
	var lastErr error

	for attempt := 0; attempt <= maxRetries; attempt++ {
		events, resCh := runner.Run(ctx, currentReq)
		for ev := range events {
			if opts.OnEvent != nil {
				opts.OnEvent(ev)
			}
		}
		lastRes = <-resCh

		if lastRes.Err != nil {
			return nil, lastRes, lastRes.Err
		}
		if strings.TrimSpace(lastRes.Output) == "" && strings.TrimSpace(lastRes.Stderr) != "" {
			return nil, lastRes, fmt.Errorf("agent produced empty output: %s", strings.TrimSpace(lastRes.Stderr))
		}

		parsed, err := contracts.ParseJSON(lastRes.Output, validate)
		if err == nil {
			return parsed, lastRes, nil
		}
		lastErr = err

		if attempt == maxRetries {
			break
		}

		// Short repair retry: send ONLY the malformed excerpt + Go error, strictly read-only.
		currentReq = Request{
			Prompt:        buildRepairPrompt(lastRes.Output, err),
			Role:          req.Role,
			Mode:          ModeReadOnly,
			ModelOverride: req.ModelOverride,
			WorkDir:       req.WorkDir,
			Timeout:       req.Timeout,
			Env:           req.Env,
		}
	}

	return nil, lastRes, fmt.Errorf("JSON contract failed after %d repair retry(s): %w", maxRetries, lastErr)
}

func buildRepairPrompt(malformed string, parseErr error) string {
	excerpt := strings.TrimSpace(malformed)
	if len(excerpt) > maxRepairExcerptLen {
		excerpt = excerpt[:maxRepairExcerptLen] + "\n... [truncated]"
	}
	return fmt.Sprintf(
		"Your previous JSON output failed strict Go parsing/validation.\n\n"+
			"Error:\n%s\n\n"+
			"Malformed output:\n%s\n\n"+
			"Return ONLY the corrected valid JSON wrapped strictly between %s and %s, with no comments or extra prose.",
		parseErr.Error(),
		excerpt,
		contracts.JSONStartMarker,
		contracts.JSONEndMarker,
	)
}
