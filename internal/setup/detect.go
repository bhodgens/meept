package setup

import (
	"context"
	"fmt"
)

// Detect returns the setup state from $MEEPT_HOME/setup.json5. When the file
// does not exist it returns a zero State carrying a fresh in-memory
// InstanceID and writes nothing.
func Detect(ctx context.Context, env Env) (*State, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("setup: detect: %w", err)
	}
	if env == nil {
		return nil, fmt.Errorf("setup: detect: nil env")
	}
	st, err := LoadState(env)
	if err != nil {
		return nil, fmt.Errorf("setup: detect: %w", err)
	}
	st.Complete = !st.UpdatedAt.IsZero()
	return st, nil
}
