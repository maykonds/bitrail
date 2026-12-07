package agents

import (
	"context"
	"fmt"
	"strings"

	"bitrail/internal/contracts"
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
	// SchemaHint optionally carries the exact JSON schema of the expected contract; it is
	// included in repair prompts so the single-shot repair call does not guess field names.
	SchemaHint string
}

// RunJSON invokes runner expecting a structured JSON contract wrapped in
// <<<BITRAIL_JSON_START>>>...<<<BITRAIL_JSON_END>>>. On parse/validation failure, it performs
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
	var total, repair Usage

	for attempt := 0; attempt <= maxRetries; attempt++ {
		events, resCh := runner.Run(ctx, currentReq)
		for ev := range events {
			if opts.OnEvent != nil {
				opts.OnEvent(ev)
			}
		}
		lastRes = <-resCh
		total.Add(lastRes.Usage)
		if attempt > 0 {
			repair.Add(lastRes.Usage)
		}
		lastRes.Usage, lastRes.RepairUsage = total, repair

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
			Prompt:        buildRepairPrompt(lastRes.Output, err, opts.SchemaHint),
			Role:          req.Role,
			Mode:          ModeReadOnly,
			ModelOverride: req.ModelOverride,
			Effort:        req.Effort,
			Ephemeral:     req.Ephemeral,
			JSONSchema:    req.JSONSchema,
			WorkDir:       req.WorkDir,
			Timeout:       req.Timeout,
			Env:           req.Env,
		}
	}

	return nil, lastRes, fmt.Errorf("JSON contract failed after %d repair retry(s): %w", maxRetries, lastErr)
}

// buildRepairPrompt sends only the relevant excerpt: from the last JSON start marker
// (where the contract lives, typically after a Markdown summary) or, without a marker,
// the LAST maxRepairExcerptLen bytes — never the beginning of the output.
func buildRepairPrompt(malformed string, parseErr error, schemaHint string) string {
	excerpt := repairExcerpt(malformed)
	var schema string
	if hint := strings.TrimSpace(schemaHint); hint != "" {
		schema = fmt.Sprintf("Expected JSON schema (contract):\n```json\n%s\n```\n\n", hint)
	}
	return fmt.Sprintf(
		"Your previous JSON output failed strict Go parsing/validation.\n\n"+
			"Error:\n%s\n\n"+
			"%s"+
			"Malformed output:\n%s\n\n"+
			"Return ONLY the corrected valid JSON wrapped strictly between %s and %s, with no comments or extra prose.",
		parseErr.Error(),
		schema,
		excerpt,
		contracts.JSONStartMarker,
		contracts.JSONEndMarker,
	)
}

func repairExcerpt(output string) string {
	text := strings.TrimSpace(output)
	if idx := strings.LastIndex(text, contracts.JSONStartMarker); idx != -1 {
		seg := text[idx:]
		if len(seg) <= maxRepairExcerptLen {
			return seg
		}
		// Keep both ends of an oversized payload: parser errors often sit near the end.
		half := maxRepairExcerptLen / 2
		return seg[:half] + fmt.Sprintf("\n... [truncated %d bytes] ...\n", len(seg)-2*half) + seg[len(seg)-half:]
	}
	if len(text) > maxRepairExcerptLen {
		return "[truncated " + fmt.Sprint(len(text)-maxRepairExcerptLen) + " leading bytes] ...\n" + text[len(text)-maxRepairExcerptLen:]
	}
	return text
}
