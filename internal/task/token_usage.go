package task

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
// columns receive usage.Total() (input + output). Idempotent per step: a
// step that already records token usage (an earlier completion, or a retry
// of the same completion) is a no-op, so a repeat never double-adds.
// Unknown step ids return ErrStepNotFound.
func (s *Store) ApplyStepTokenUsage(stepID string, usage TokenUsage) error {
	if stepID == "" {
		return fmt.Errorf("ApplyStepTokenUsage: empty step id")
	}
	total := usage.Total()
	if total <= 0 {
		return nil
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
		taskID  string
		current int64
	)
	err = tx.QueryRowContext(ctx,
		`SELECT task_id, COALESCE(token_usage, 0) FROM task_steps WHERE id = ?`, stepID,
	).Scan(&taskID, &current)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s", ErrStepNotFound, stepID)
	}
	if err != nil {
		return fmt.Errorf("failed to read step %s for token usage: %w", stepID, err)
	}
	if current != 0 {
		// Already recorded: idempotent retry, no double-add.
		return nil
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx,
		`UPDATE task_steps SET token_usage = token_usage + ?, updated_at = ? WHERE id = ?`,
		total, now, stepID,
	); err != nil {
		return fmt.Errorf("failed to add step token_usage for %s: %w", stepID, err)
	}
	if err := addTaskTokenUsageExec(ctx, tx, taskID, total, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit step token usage %s: %w", stepID, err)
	}
	committed = true
	return nil
}
