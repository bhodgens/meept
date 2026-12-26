package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/tools/mcp"
)

// ph builds a "${NAME}" env placeholder token.
func ph(name string) string { return "$" + "{" + name + "}" }

// TestMCPHandleSetEnabled_KeepsPlaceholdersOnDisk_Pin (#332,
// non-vacuity pin on the PRODUCTION construction site): seed a real
// mcp_servers.json5 with ${VAR} headers (env var SET, so the old
// expanding-load path materializes the secret), drive the REAL
// handleSetEnabled toggle, then assert the on-disk file still contains the
// literal placeholder and never the secret value. Reverting the raw-
// preserving load/save in handleSetEnabled turns this test red.
func TestMCPHandleSetEnabled_KeepsPlaceholdersOnDisk_Pin(t *testing.T) {
	const secretValue = "tok-332-pin-material-77c"
	t.Setenv("ISSUE332_RPC_TOKEN", secretValue)

	// The server stays enabled=false, so Manager.Reload skips starting it:
	// no subprocess, no network — the persistence behavior under test is
	// exactly the load->mutate->save round-trip the toggle performs.
	path := filepath.Join(t.TempDir(), "mcp_servers.json5")
	seed := fmt.Sprintf(`{
  "servers": [
    {
      "name": "http-srv",
      "type": "http",
      "url": "https://mcp.example.com/mcp",
      "headers": { "X-Auth": %q },
      "enabled": false
    }
  ]
}`, ph("ISSUE332_RPC_TOKEN"))
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}

	manager := mcp.NewManager(nil)
	t.Cleanup(manager.StopAll)
	handler := NewMCPHandler(manager, path)

	params := json.RawMessage(`{"name":"http-srv","enabled":false}`)
	if _, err := handler.handleSetEnabled(context.Background(), params); err != nil {
		t.Fatalf("handleSetEnabled: %v", err)
	}

	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	s := string(saved)
	if !strings.Contains(s, "${ISSUE332_RPC_TOKEN}") {
		t.Errorf("toggle persisted the file WITHOUT the placeholder:\n%s", s)
	}
	if strings.Contains(s, secretValue) {
		t.Errorf("toggle persisted the PLAINTEXT secret into mcp config")
	}
	// The toggle itself must have landed.
	disk, err := config.LoadMCPConfig(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(disk.Servers) != 1 || disk.Servers[0].IsEnabled() {
		t.Errorf("enabled flag not persisted: %+v", disk.Servers)
	}
}
