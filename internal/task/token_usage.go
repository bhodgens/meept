package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// TokenUsage is the structured token/cost usage carried by the step-job
// completion envelope (session-fidelity C-D2, master GC6). The JSON wire
// keys are the contract: input_tokens, output_tokens, cached_tokens,
// reasoning_tokens, cost_usd.
type TokenUsage struct {
	InputTokens     int64   `json:"input_tokens"`
	OutputTokens    int64   `json:"output_tokens"`
	CachedTokens    int64   `json:"cached_tokens"`
	ReasoningTokens int64   `json:"reasoning_tokens"`
	CostUSD         float64 `json:"cost_usd"`
}

// Total is the token total persisted into the integer task_steps.token_usage
// and tasks.token_usage columns: input + output. Cached tokens are a
// reported subset of input tokens and reasoning tokens a subset of output
// tokens, so adding them would double-count.
func (u TokenUsage) Total() int64 { return u.InputTokens + u.OutputTokens }

// IsZero reports whether no usage field carries a value. A zero usage is a
// no-op for ApplyStepTokenUsage (absent provider report).
func (u TokenUsage) IsZero() bool { return u == TokenUsage{} }

// add returns the field-wise sum of two usage records (issue #492 task
// accumulation). CostUSD is summed as reported (no clamping).
func (u TokenUsage) add(other TokenUsage) TokenUsage {
	return TokenUsage{
		InputTokens:     u.InputTokens + other.InputTokens,
		OutputTokens:    u.OutputTokens + other.OutputTokens,
		CachedTokens:    u.CachedTokens + other.CachedTokens,
		ReasoningTokens: u.ReasoningTokens + other.ReasoningTokens,
		CostUSD:         u.CostUSD + other.CostUSD,
	}
}

// Subtract returns u - other field-wise, clamping every field at zero: a
// metric sum that is smaller than the recorded envelope (the two sources need
// not agree) must never subtract below zero. Used to derive a retried
// attempt's incremental spend from an accumulated usage record (B-03).
func (u TokenUsage) Subtract(other TokenUsage) TokenUsage {
	clamp := func(a, b int64) int64 {
		if a < b {
			return 0
		}
		return a - b
	}
	cost := u.CostUSD - other.CostUSD
	if cost < 0 {
		cost = 0
	}
	return TokenUsage{
		InputTokens:     clamp(u.InputTokens, other.InputTokens),
		OutputTokens:    clamp(u.OutputTokens, other.OutputTokens),
		CachedTokens:    clamp(u.CachedTokens, other.CachedTokens),
		ReasoningTokens: clamp(u.ReasoningTokens, other.ReasoningTokens),
		CostUSD:         cost,
	}
}

// ParseTokenUsageJSON decodes a persisted structured usage JSON string.
// Empty/blank input means "no recorded breakdown" and returns the zero
// usage with no error; malformed JSON is an error so corruption is visible
// rather than silently dropped.
func ParseTokenUsageJSON(raw string) (TokenUsage, error) {
	var u TokenUsage
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return u, nil
	}
	if err := json.Unmarshal([]byte(trimmed), &u); err != nil {
		return TokenUsage{}, fmt.Errorf("parse token usage json: %w", err)
	}
	return u, nil
}

// tokenExecer is the write handle shared by the autocommit add helper and
// the transaction inside ApplyStepTokenUsage.
type tokenExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// addTaskTokenUsageExec is the single implementation of AddTokenUsage's
// SQL semantics; Store.AddTokenUsage (autocommit) and ApplyStepTokenUsage
// (transaction) both route through it so the delta rule cannot drift.
func addTaskTokenUsageExec(ctx context.Context, exec tokenExecer, taskID string, delta int64, now string) error {
	_, err := exec.ExecContext(ctx,
		`UPDATE tasks SET token_usage = token_usage + ?, updated_at = ? WHERE id = ?`,
		delta, now, taskID)
	if err != nil {
		return fmt.Errorf("failed to add token_usage: %w", err)
	}
	return nil
}

// ApplyStepTokenUsage adds a completed step's envelope usage to the step
// row and its parent task row in ONE transaction. The integer token_usage
// columns receive usage.Total() (input + output); the structured breakdown
// is persisted as JSON on the step and accumulated field-wise (including
// cost_usd) into the task's token_usage_json. Idempotent per step: a step
// that already records token usage or a usage JSON breakdown (an earlier
// completion, or a retry of the same completion) is a no-op, so a repeat
// never double-adds either the integers or the JSON. Unknown step ids
// return ErrStepNotFound.
func (s *Store) ApplyStepTokenUsage(stepID string, usage TokenUsage) error {
	if stepID == "" {
		return fmt.Errorf("ApplyStepTokenUsage: empty step id")
	}
	if usage.IsZero() {
		return nil
	}
	total := usage.Total()

	usageJSON, err := json.Marshal(usage)
	if err != nil {
		return fmt.Errorf("failed to marshal step token usage %s: %w", stepID, err)
	}

	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return fmt.Errorf("failed to begin transaction for step token usage %s: %w", stepID, err)
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		if rerr := tx.Rollback(); rerr != nil && !errors.Is(rerr, sql.ErrTxDone) {
			s.logger.Warn("task store: rollback failed after step token usage error",
				"step_id", stepID, "error", rerr)
		}
	}()

	var (
		taskID      string
		current     int64
		currentJSON string
	)
	err = tx.QueryRowContext(ctx,
		`SELECT task_id, COALESCE(token_usage, 0), COALESCE(token_usage_json, '') FROM task_steps WHERE id = ?`, stepID,
	).Scan(&taskID, &current, &currentJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s", ErrStepNotFound, stepID)
	}
	if err != nil {
		return fmt.Errorf("failed to read step %s for token usage: %w", stepID, err)
	}
	if current != 0 || strings.TrimSpace(currentJSON) != "" {
		// Already recorded: idempotent retry, no double-add and no JSON change.
		return nil
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx,
		`UPDATE task_steps SET token_usage = token_usage + ?, token_usage_json = ?, updated_at = ? WHERE id = ?`,
		total, string(usageJSON), now, stepID,
	); err != nil {
		return fmt.Errorf("failed to add step token_usage for %s: %w", stepID, err)
	}

	// Accumulate the structured breakdown into the parent task's JSON in
	// the same transaction. An empty existing value is the zero usage.
	var taskJSON string
	err = tx.QueryRowContext(ctx,
		`SELECT COALESCE(token_usage_json, '') FROM tasks WHERE id = ?`, taskID,
	).Scan(&taskJSON)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("failed to read task %s token usage json: %w", taskID, err)
	}
	prior, err := ParseTokenUsageJSON(taskJSON)
	if err != nil {
		return fmt.Errorf("failed to decode task %s token usage json: %w", taskID, err)
	}
	mergedJSON, err := json.Marshal(prior.add(usage))
	if err != nil {
		return fmt.Errorf("failed to marshal task %s token usage json: %w", taskID, err)
	}

	if err := addTaskTokenUsageExec(ctx, tx, taskID, total, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE tasks SET token_usage_json = ?, updated_at = ? WHERE id = ?`,
		string(mergedJSON), now, taskID,
	); err != nil {
		return fmt.Errorf("failed to set task %s token usage json: %w", taskID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit step token usage %s: %w", stepID, err)
	}
	committed = true
	return nil
}

// ApplyStepTokenUsageDelta accrues an ADDITIONAL usage record onto a step that
// already carries usage — a retried attempt — and its parent task in one
// transaction, returning the step's new integer total and JSON breakdown.
//
// ApplyStepTokenUsage's idempotency ("already recorded" => no-op) is correct
// for a duplicate completion of the SAME attempt, but it also silently dropped
// a retried attempt's spend: the C-05 attempt reset clears only the timestamps,
// so token_usage/token_usage_json survive the reset to pending and the next
// completion hit the no-op (B-03). This path adds the delta instead.
//
// It is deliberately NOT idempotent: the caller guarantees one call per
// attempt, and the tactical completion guard drops a stale/duplicate
// completion event for a superseded attempt before it reaches the accounting.
func (s *Store) ApplyStepTokenUsageDelta(stepID string, delta TokenUsage) (int64, string, error) {
	if stepID == "" {
		return 0, "", fmt.Errorf("ApplyStepTokenUsageDelta: empty step id")
	}
	if delta.IsZero() {
		return 0, "", nil
	}
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return 0, "", fmt.Errorf("failed to begin transaction for step token usage delta %s: %w", stepID, err)
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		if rerr := tx.Rollback(); rerr != nil && !errors.Is(rerr, sql.ErrTxDone) {
			s.logger.Warn("task store: rollback failed after step token usage delta error",
				"step_id", stepID, "error", rerr)
		}
	}()

	var (
		taskID      string
		current     int64
		currentJSON string
	)
	err = tx.QueryRowContext(ctx,
		`SELECT task_id, COALESCE(token_usage, 0), COALESCE(token_usage_json, '') FROM task_steps WHERE id = ?`, stepID,
	).Scan(&taskID, &current, &currentJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", fmt.Errorf("%w: %s", ErrStepNotFound, stepID)
	}
	if err != nil {
		return 0, "", fmt.Errorf("failed to read step %s for token usage delta: %w", stepID, err)
	}

	priorStep, err := ParseTokenUsageJSON(currentJSON)
	if err != nil {
		return 0, "", fmt.Errorf("failed to decode step %s token usage json: %w", stepID, err)
	}
	mergedStep := priorStep.add(delta)
	mergedStepJSON, err := json.Marshal(mergedStep)
	if err != nil {
		return 0, "", fmt.Errorf("failed to marshal step %s token usage delta: %w", stepID, err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx,
		`UPDATE task_steps SET token_usage = token_usage + ?, token_usage_json = ?, updated_at = ? WHERE id = ?`,
		delta.Total(), string(mergedStepJSON), now, stepID,
	); err != nil {
		return 0, "", fmt.Errorf("failed to add step %s token_usage delta: %w", stepID, err)
	}

	var taskJSON string
	err = tx.QueryRowContext(ctx,
		`SELECT COALESCE(token_usage_json, '') FROM tasks WHERE id = ?`, taskID,
	).Scan(&taskJSON)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, "", fmt.Errorf("failed to read task %s token usage json: %w", taskID, err)
	}
	priorTask, err := ParseTokenUsageJSON(taskJSON)
	if err != nil {
		return 0, "", fmt.Errorf("failed to decode task %s token usage json: %w", taskID, err)
	}
	mergedTaskJSON, err := json.Marshal(priorTask.add(delta))
	if err != nil {
		return 0, "", fmt.Errorf("failed to marshal task %s token usage json: %w", taskID, err)
	}
	if err := addTaskTokenUsageExec(ctx, tx, taskID, delta.Total(), now); err != nil {
		return 0, "", err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE tasks SET token_usage_json = ?, updated_at = ? WHERE id = ?`,
		string(mergedTaskJSON), now, taskID,
	); err != nil {
		return 0, "", fmt.Errorf("failed to set task %s token usage json: %w", taskID, err)
	}
	if err := tx.Commit(); err != nil {
		return 0, "", fmt.Errorf("failed to commit step token usage delta %s: %w", stepID, err)
	}
	committed = true
	return current + delta.Total(), string(mergedStepJSON), nil
}
