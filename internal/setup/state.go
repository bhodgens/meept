package setup

import (
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/tailscale/hujson"

	"github.com/bhodgens/meept/internal/configwrite"
	"github.com/bhodgens/meept/pkg/id"
)

// statePath is the setup state file inside the env home.
func statePath(env Env) string {
	return filepath.Join(env.Home(), "setup.json5")
}

// LoadState reads $MEEPT_HOME/setup.json5. A missing file returns a zero State
// carrying a fresh InstanceID in memory without writing anything.
func LoadState(env Env) (*State, error) {
	if env == nil {
		return nil, fmt.Errorf("setup: LoadState: nil env")
	}
	path := statePath(env)
	if !env.FileExists(path) {
		return &State{InstanceID: id.Generate("inst-")}, nil
	}
	raw, err := env.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("setup: load state %s: %w", path, err)
	}
	std, err := hujson.Standardize([]byte(configwrite.QuoteBareKeys(string(raw))))
	if err != nil {
		return nil, fmt.Errorf("setup: parse state %s: %w", path, err)
	}
	var st State
	if err := json.Unmarshal(std, &st); err != nil {
		return nil, fmt.Errorf("setup: decode state %s: %w", path, err)
	}
	if st.Version == 0 {
		st.Version = StateVersion
	}
	if st.InstanceID == "" {
		st.InstanceID = id.Generate("inst-")
	}
	return &st, nil
}

// SaveState writes st to $MEEPT_HOME/setup.json5 at mode 0600 via an atomic
// temp-and-rename write.
func SaveState(env Env, st *State) error {
	if env == nil {
		return fmt.Errorf("setup: SaveState: nil env")
	}
	if st == nil {
		return fmt.Errorf("setup: SaveState: nil state")
	}
	out := *st
	if out.Version == 0 {
		out.Version = StateVersion
	}
	if out.InstanceID == "" {
		out.InstanceID = id.Generate("inst-")
	}
	if out.Completed == nil {
		out.Completed = []string{}
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return fmt.Errorf("setup: encode state: %w", err)
	}
	data = append(data, '\n')
	path := statePath(env)
	if err := env.WriteFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("setup: save state %s: %w", path, err)
	}
	st.Version = out.Version
	st.InstanceID = out.InstanceID
	if st.Completed == nil {
		st.Completed = out.Completed
	}
	return nil
}
