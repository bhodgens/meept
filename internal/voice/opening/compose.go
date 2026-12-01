package opening

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
)

const (
	// defaultMaxChars is the per-line cap when Input.MaxChars is 0 (CP5).
	defaultMaxChars = 160
	// maxVariants is the hard cap on returned lines (CP5).
	maxVariants = 5
)

// Caller carries what the composer is allowed to know about the person on
// the other end of the call.
type Caller struct {
	Name            string
	Known           bool
	LastCallSummary string
}

// Input is one compose request.
type Input struct {
	EmployeeID string
	Persona    string // employee persona text; NEVER logged
	Goal       string // call objective
	Caller     Caller
	Variants   int // capped at 5 by the caller
	MaxChars   int // per-line cap; 0 -> 160
}

// Composer turns a call's context into speakable opening lines.
type Composer interface {
	Compose(ctx context.Context, in Input) ([]string, error)
}

// LLMComposer performs ONE non-streaming completion. It is not a turn: no
// transcript rows, no tools, no budget consumer beyond the call itself, no
// metrics row, no semantic-cache put. llm.Chatter.Chat carries NO tools
// parameter (tools live on the client), so "tools off" means "a chatter with
// no tools attached" and the testable pin is exactly one Chat call.
// Completion encoding (2026-12-01): one line per variant, newline-separated.
//
// llm.Client.Warm is deliberately NOT used here: Warm discards the completion
// and pins max_tokens to 1 (internal/llm/warm.go), so it can never return
// opening lines. Do not "reuse" it.
type LLMComposer struct{ Chatter llm.Chatter }

// Compose builds the prompt, makes exactly one non-streaming Chat call and
// returns the normalized, truncated opening lines. There are no retries: the
// caller owns fallback to the configured voice.opening.lines. On a chatter
// error the wrapped error is returned with no partial lines.
func (c *LLMComposer) Compose(ctx context.Context, in Input) ([]string, error) {
	if c == nil || c.Chatter == nil {
		return nil, errors.New("opening: no chatter configured")
	}

	resp, err := c.Chatter.Chat(ctx, buildMessages(in))
	if err != nil {
		return nil, fmt.Errorf("opening: compose: %w", err)
	}

	maxChars := in.MaxChars
	if maxChars <= 0 {
		maxChars = defaultMaxChars
	}
	limit := clampVariants(in.Variants)

	lines := make([]string, 0, limit)
	if resp == nil {
		return lines, nil
	}
	for _, raw := range strings.Split(resp.Content, "\n") {
		// The ONE normalize call site: the returned text is what the render
		// path and the say path hash through clipstore.ClipKey.
		line := NormalizeLine(raw)
		if line == "" {
			continue
		}
		line = truncateLine(line, maxChars)
		if line == "" {
			continue
		}
		lines = append(lines, line)
		if len(lines) == limit {
			break
		}
	}
	return lines, nil
}

// clampVariants maps Input.Variants into 1..maxVariants; 0 means 1.
func clampVariants(v int) int {
	if v < 1 {
		return 1
	}
	if v > maxVariants {
		return maxVariants
	}
	return v
}
